package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ChatQuery searches messages or pages through a specific original message.
type ChatQuery struct {
	Before    time.Time `json:"-"`
	Query     string    `json:"query,omitempty"`
	Source    string    `json:"source,omitempty"`
	MessageID string    `json:"message_id,omitempty"`
	Offset    int       `json:"offset,omitempty"`
	Start     int       `json:"start,omitempty"`
}

type ChatExcerpt struct {
	Source string    `json:"source"`
	Name   string    `json:"name"`
	ID     string    `json:"message_id"`
	At     time.Time `json:"at"`
	Author string    `json:"author"`
	Text   string    `json:"text"`
	Next   int       `json:"next_start,omitempty"`
}

type chatLine struct {
	ID, Role, From, Text string
	BotID                string `json:"bot_id"`
	ToBotID              string `json:"to_bot_id"`
	At                   time.Time
}

type chatIndexFile struct {
	info  os.FileInfo
	lines []chatLine
}

// Cached rows exclude attachment payloads, credentials and internal tool logs.
// Replacing a transcript (for example during import) invalidates the index.
func (s *Store) chatLinesLocked(path string) ([]chatLine, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		delete(s.chatIndex, path)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	idx := s.chatIndex[path]
	start := int64(0)
	if idx.info != nil && os.SameFile(idx.info, info) {
		if idx.info.Size() == info.Size() && idx.info.ModTime().Equal(info.ModTime()) {
			return idx.lines, nil
		}
		if idx.info.Size() < info.Size() {
			start = idx.info.Size()
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if start == 0 {
		idx.lines = nil
	} else if _, err = f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 16<<10), 32<<20)
	for sc.Scan() {
		var row struct {
			chatLine
			Attachments []struct{ Name string } `json:"attachments"`
		}
		if json.Unmarshal(sc.Bytes(), &row) != nil || (row.Role != "user" && row.Role != "assistant") || legacyHandoffNotice(row.Role, row.From, row.BotID, row.ToBotID, row.Text) {
			continue
		}
		for _, a := range row.Attachments {
			row.Text += "\n[" + a.Name + "]"
		}
		if row.Text != "" {
			idx.lines = append(idx.lines, row.chatLine)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if s.chatIndex == nil {
		s.chatIndex = make(map[string]chatIndexFile)
	}
	idx.info = info
	s.chatIndex[path] = idx
	return idx.lines, nil
}

func recallKeywords(query string) []string {
	terms := map[string]bool{}
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		terms[word] = true
		var last rune
		for _, r := range word {
			if unicode.Is(unicode.Han, r) && unicode.Is(unicode.Han, last) {
				terms[string([]rune{last, r})] = true
			}
			last = r
		}
	}
	out := make([]string, 0, len(terms))
	for term := range terms {
		out = append(out, term)
	}
	slices.Sort(out)
	return out
}

type recallHit struct {
	line                chatLine
	source, name, owner string
	score               int
}

type chatSource struct {
	id, name, owner string
	room            *Room
	rows            []chatLine
}

// Take a consistent, read-only view of authorized sources under the store lock.
// Ranking uses immutable rows outside the lock so other turns can persist replies.
func (s *Store) chatSources(bot, room, filter string) ([]chatSource, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rooms, err := s.roomsLocked()
	if err != nil {
		return nil, nil, err
	}
	var audience []string
	if room != "" {
		idx := slices.IndexFunc(rooms, func(r Room) bool { return r.ID == room && contains(r.Members, bot) })
		if idx < 0 {
			return nil, nil, errors.New("伙伴已离开群聊")
		}
		audience = rooms[idx].Members
	}
	var sources []chatSource
	add := func(source chatSource, path string) error {
		if filter != "" && filter != source.id && !strings.EqualFold(filter, source.name) {
			return nil
		}
		source.rows, err = s.chatLinesLocked(path)
		if err == nil {
			sources = append(sources, source)
		}
		return err
	}
	threads, err := s.threadIndexLocked()
	if err != nil {
		return nil, nil, err
	}
	spoke := map[string]bool{}
	for _, t := range threads {
		if t.RoomID != "" {
			if t.BotID == bot {
				spoke[t.RoomID] = true
			}
			continue
		}
		if room != "" || t.Kind == "merged" || (t.BotID != bot && t.AskerID != bot) {
			continue
		}
		name := t.Title
		if t.ID == bot {
			name = "私聊"
		}
		if err := add(chatSource{id: t.ID, name: name, owner: t.BotID}, s.conversationPath(t)); err != nil {
			return nil, nil, err
		}
	}
	for i := range rooms {
		r := &rooms[i]
		if !spoke[r.ID] && !contains(r.Members, bot) && !slices.ContainsFunc(r.PreviousRosters, func(roster RoomRoster) bool { return contains(roster.Members, bot) }) {
			continue
		}
		if err := add(chatSource{id: r.ID, name: r.Name, room: r, owner: bot}, s.roomTranscriptPath(r.ID)); err != nil {
			return nil, nil, err
		}
	}
	return sources, audience, nil
}

// RecallChats returns only records witnessed by the bot. In a shared room,
// records from another room must also be visible to every current participant.
func (s *Store) RecallChats(bot, room string, q ChatQuery, automatic bool, skipID string) ([]ChatExcerpt, error) {
	if !validID(bot) || len(q.Query) > 4096 || q.Offset < 0 || q.Start < 0 {
		return nil, errors.New("无效的聊天记录查询")
	}
	sources, audience, err := s.chatSources(bot, room, q.Source)
	if err != nil {
		return nil, err
	}
	query := strings.ToLower(strings.TrimSpace(q.Query))
	terms := recallKeywords(query)
	genericRecall := automatic && slices.ContainsFunc([]string{"群", "之前", "上次", "刚才", "group", "earlier", "remember", "last time"}, func(word string) bool { return strings.Contains(query, word) })
	var hits []recallHit
	for _, src := range sources {
		for _, m := range src.rows {
			if !q.Before.IsZero() && m.At.After(q.Before) || skipID != "" && m.ID == skipID || q.MessageID != "" && m.ID != q.MessageID {
				continue
			}
			if r := src.room; r != nil {
				readers := r.readersAt(m.At)
				if !contains(readers, bot) && m.BotID != bot {
					continue
				}
				if room != "" && r.ID != room && slices.ContainsFunc(audience, func(id string) bool { return !contains(readers, id) }) {
					continue
				}
			}
			score := 0
			if len(terms) > 0 && q.MessageID == "" {
				text := strings.ToLower(src.name + " " + m.From + " " + m.Text)
				for _, term := range terms {
					if strings.Contains(text, term) {
						score++
					}
				}
				if strings.Contains(text, query) {
					score += len(terms) + 1
				}
				if score == 0 && (!genericRecall || src.room == nil || src.id == room) {
					continue
				}
			}
			hits = append(hits, recallHit{line: m, source: src.id, name: src.name, owner: src.owner, score: score})
		}
	}
	slices.SortStableFunc(hits, func(a, b recallHit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		return b.line.At.Compare(a.line.At)
	})
	limit, width := 12, 1000
	if automatic {
		limit, width = 6, 480
	}
	if q.MessageID != "" {
		width = 4000
	}
	out := []ChatExcerpt{}
	for _, h := range hits[min(q.Offset, len(hits)):] {
		m := h.line
		author := m.From
		if author == "" {
			if m.Role == "assistant" {
				author = h.owner
			} else {
				author = "用户"
			}
		}
		runes := []rune(m.Text)
		start := min(q.Start, len(runes))
		if start == 0 && q.MessageID == "" && len(runes) > width {
			// A natural-language question may only share a keyword with the answer.
			lower := strings.ToLower(m.Text)
			at := strings.Index(lower, query)
			if at < 0 {
				longest := 0
				for _, term := range terms {
					if len(term) > longest {
						if i := strings.Index(lower, term); i >= 0 {
							at, longest = i, len(term)
						}
					}
				}
			}
			if at > 0 {
				start = max(0, len([]rune(lower[:at]))-width/4)
			}
		}
		end := min(start+width, len(runes))
		entry := ChatExcerpt{ID: m.ID, At: m.At, Source: h.source, Name: h.name, Author: author, Text: string(runes[start:end])}
		if end < len(runes) {
			entry.Next = end
		}
		out = append(out, entry)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
