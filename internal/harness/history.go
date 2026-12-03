package harness

import (
	"encoding/json"
	"slices"
	"strings"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

// modelHistory projects the visible transcript into the speaker's perspective.
// Keep recent observations across turns without replaying every tool log and
// desktop frame in a long conversation. The stored transcript stays intact.
func modelHistory(history []store.Message, t *turn, review bool) []driver.HistoryMessage {
	var messages []driver.HistoryMessage
	remainingText := 48_000 // retain the tail of long-lived conversations; originals remain searchable
	remainingResults, remainingFrames, frameBytes := 6, 4, 12<<20
	for _, m := range slices.Backward(history) {
		if (m.ID == t.user.ID && !review) || (m.Role != "user" && m.Role != "assistant") {
			continue
		}
		role, text := m.Role, messageText(m)
		images := modelImages(m.Attachments)
		if m.Role == "assistant" {
			var notes []string
			for i, name := range slices.Backward(m.Tools) {
				if remainingResults == 0 {
					break
				}
				result, ok := m.ToolResults[i]
				if !ok {
					continue
				}
				output := []rune(result.Output)
				if len(output) > 1200 {
					output = append(output[:1200], '…')
				}
				line, _ := json.Marshal(struct {
					Tool string `json:"tool"`
					store.ToolResult
				}{clip(name, 120), store.ToolResult{Status: result.Status, Output: string(output)}})
				notes = append(notes, string(line))
				remainingResults--
			}
			if len(notes) > 0 {
				slices.Reverse(notes)
				text += "\n\nRecorded tool results (observations):\n" + strings.Join(notes, "\n")
			}
			slices.Reverse(images)
			omitted := false
			images = slices.DeleteFunc(images, func(a driver.Attachment) bool {
				if !strings.HasPrefix(a.Name, "computer-") {
					return false
				}
				if remainingFrames == 0 || len(a.Data) > frameBytes {
					omitted = true
					return true
				}
				remainingFrames--
				frameBytes -= len(a.Data)
				return false
			})
			slices.Reverse(images)
			if omitted {
				text += "\n[Earlier desktop capture omitted.]"
			}
		}
		if t.roomID != "" && m.From != "" {
			sender := m.From
			if m.ToBotID != "" {
				sender += " (to @" + m.ToBotID + ")"
			}
			text = sender + ": " + text
		}
		if t.roomID != "" && role == "assistant" && m.BotID != "" && m.BotID != t.bot.ID {
			role = "user"
		}
		if remainingText <= 0 || len(messages) >= 120 {
			break
		}
		runes := []rune(text)
		if len(runes) > remainingText {
			text = "…" + string(runes[len(runes)-remainingText:])
		}
		remainingText -= len(runes)
		messages = append(messages, driver.HistoryMessage{Role: role, Text: text, Attachments: images})
	}
	slices.Reverse(messages)
	return messages
}
