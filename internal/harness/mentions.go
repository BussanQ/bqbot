package harness

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"bqbot/internal/store"
)

// ErrRoomAddress indicates that an addressed group member could not be resolved.
var ErrRoomAddress = errors.New("无法确定群聊接收者")

// Match the longest member name at each @, in the order the user wrote
// them. Explicit @{id} tokens also work for members named "everyone".
func roomMentions(room store.Room, bots []store.Bot, text string) ([]string, error) {
	return parseRoomMentions(room, bots, text, false)
}

// A peer can ask one member a follow-up by opening a reply with their mention.
// Names in the rest of the reply, including quoted names, are just text.
func parseRoomMentions(room store.Room, bots []store.Bot, text string, firstOnly bool) ([]string, error) {
	if !strings.ContainsAny(text, "@＠") {
		return nil, nil
	}
	aliases := map[string][]string{}
	for _, bot := range bots {
		if member(room, bot.ID) {
			name := strings.ToLower(bot.Name)
			if name != "" {
				aliases[name] = append(aliases[name], bot.ID)
			}
		}
	}
	for _, id := range room.Members {
		aliases[id] = []string{id}
	}
	aliases["everyone"], aliases["所有人"] = room.Members, room.Members
	names := slices.SortedFunc(maps.Keys(aliases), func(a, b string) int { return len(b) - len(a) })

	var recipients []string
	add := func(ids []string) {
		for _, id := range ids {
			if !slices.Contains(recipients, id) {
				recipients = append(recipients, id)
			}
		}
	}
	text = strings.ReplaceAll(strings.ToLower(text), "＠", "@")
	lastTokenEnd := -1
	for pos := 0; pos < len(text); {
		offset := strings.IndexByte(text[pos:], '@')
		if offset < 0 {
			break
		}
		start := pos + offset
		if firstOnly && start != 0 {
			return nil, nil
		}
		pos = start + 1
		if start > 0 && start != lastTokenEnd {
			prev, _ := utf8.DecodeLastRuneInString(text[:start])
			if !mentionBoundary(prev) {
				continue
			}
		}
		tail := text[pos:]
		if strings.HasPrefix(tail, "{") {
			id, _, ok := strings.Cut(tail[1:], "}")
			if !ok || !member(room, id) {
				return nil, fmt.Errorf("%w：请从 @ 列表重新选择成员", ErrRoomAddress)
			}
			add([]string{id})
			if firstOnly {
				return recipients, nil
			}
			pos += len(id) + 2
			lastTokenEnd = pos
			continue
		}
		for _, name := range names {
			if !strings.HasPrefix(tail, name) {
				continue
			}
			if len(tail) > len(name) {
				next, _ := utf8.DecodeRuneInString(tail[len(name):])
				if !mentionBoundary(next) {
					continue
				}
			}
			ids := aliases[name]
			if len(ids) > 1 && name != "everyone" && name != "所有人" {
				return nil, fmt.Errorf("%w：%s 有重名，请从 @ 列表选择", ErrRoomAddress, name)
			}
			add(ids)
			if firstOnly {
				if name == "everyone" || name == "所有人" {
					return nil, nil
				}
				return recipients, nil
			}
			pos += len(name)
			lastTokenEnd = pos
			break
		}
		if lastTokenEnd != pos && strings.TrimSpace(text[:start]) == "" {
			next, _ := utf8.DecodeRuneInString(tail)
			if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '-' || next == '_' {
				return nil, fmt.Errorf("%w：请从 @ 列表选择群成员", ErrRoomAddress)
			}
		}
	}
	return recipients, nil
}

func mentionBoundary(r rune) bool {
	return unicode.IsSpace(r) || unicode.Is(unicode.Han, r) || strings.ContainsRune("@,.:;!?，。；：！？、（）【】「」()[]{}", r)
}
