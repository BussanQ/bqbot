package store

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// MergePrivateChats imports former user-created chats (including archived ones)
// into their owner's main chat. Original files stay in place. The index is the
// last write, so an interrupted import can safely replay by message and note ID.
func (s *Store) MergePrivateChats() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	threads, err := s.threadIndexLocked()
	if err != nil {
		return err
	}
	byBot := map[string][]Thread{}
	for i, t := range threads {
		if t.ID == t.BotID || t.AskerID != "" || t.RoomID != "" || t.Kind != "" {
			continue
		}
		byBot[t.BotID] = append(byBot[t.BotID], t)
		threads[i].Kind, threads[i].Closed = "merged", true
	}
	if len(byBot) == 0 {
		return nil
	}
	bots, err := s.readBots()
	if err != nil {
		return err
	}
	for i := range bots {
		bot := &bots[i]
		if sources := byBot[bot.ID]; len(sources) > 0 {
			if err := s.mergeChatFiles(bot.ID, sources); err != nil {
				return err
			}
			bot.Cursor = ""
		}
	}
	for i := range threads {
		t := &threads[i]
		if t.ID == t.BotID && len(byBot[t.BotID]) > 0 {
			t.Cursor, t.Summary, t.SummaryThrough = "", "", ""
			t.Revision++
		}
	}
	if err := s.writeBots(bots); err != nil {
		return err
	}
	return writeJSON(s.threadIndexPath(), threads)
}

func (s *Store) mergeChatFiles(bot string, sources []Thread) error {
	var messages []Message
	var notes []Memory
	seenMessages := map[string]bool{}
	seenNotes := map[string]Memory{}
	for _, t := range append([]Thread{{ID: bot, BotID: bot}}, sources...) {
		rows, err := decodeMessages(s.conversationPath(t), true)
		if err != nil {
			return err
		}
		for i, m := range rows {
			if m.ID == "" {
				m.ID = fmt.Sprintf("legacy-%s-%d", t.ID, i)
			}
			if !seenMessages[m.ID] {
				seenMessages[m.ID] = true
				m.ThreadID = bot
				messages = append(messages, m)
			}
		}
		var local []Memory
		if err := readJSONFile(s.memoryPath(t.ID), &local); err != nil {
			return err
		}
		for _, note := range local {
			if other, ok := seenNotes[note.ID]; ok && other.Text != note.Text {
				// A note ID used to be unique only within its chat.
				sum := sha256.Sum256([]byte(t.ID + "/" + note.ID))
				note.ID = fmt.Sprintf("legacy-%x", sum[:12])
			}
			if _, exists := seenNotes[note.ID]; !exists {
				seenNotes[note.ID] = note
				notes = append(notes, note)
			}
		}
	}
	slices.SortStableFunc(messages, func(a, b Message) int { return a.At.Compare(b.At) })
	if err := writeAtomic(s.threadPath(bot), func(w io.Writer) error {
		buf := bufio.NewWriter(w)
		enc := json.NewEncoder(buf)
		for _, m := range messages {
			if err := enc.Encode(m); err != nil {
				return err
			}
		}
		return buf.Flush()
	}); err != nil {
		return err
	}
	if len(notes) == 0 {
		return nil
	}
	path := s.memoryPath(bot)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeJSON(path, notes)
}
