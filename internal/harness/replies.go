package harness

import (
	"errors"
	"fmt"
	"strings"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

// ChatInput addresses a follow-up by message ID. Sender identity and quoted
// text are resolved by the harness inside the destination conversation.
type ChatInput struct {
	Text        string              `json:"text"`
	Attachments []driver.Attachment `json:"attachments,omitempty"`
	Mode        string              `json:"mode,omitempty"`
	ReplyTo     string              `json:"reply_to,omitempty"`
}

// ErrReplyTarget indicates that the referenced message is outside this conversation or has disappeared.
var ErrReplyTarget = errors.New("找不到这段对话中的原消息")

// resolveReplyLocked also accepts visible, streaming answers. Such a reply
// quotes the portion the user could read when they sent their follow-up.
func (h *Harness) resolveReplyLocked(threadID, roomID, id string) (*store.MessageReference, error) {
	if id == "" {
		return nil, nil
	}
	for _, t := range h.running {
		if t.roomID != roomID || (roomID == "" && t.thread.ID != threadID) || t.reply.ID != id {
			continue
		}
		if t.reply.Text != "" || len(t.reply.Attachments) != 0 || len(t.reply.Tools) != 0 {
			return h.reference(t.reply, threadID), nil
		}
	}
	var history []store.Message
	var err error
	if roomID != "" {
		history, err = h.Store.RoomTranscript(roomID)
	} else {
		history, err = h.Store.ThreadTranscript(threadID)
	}
	if err != nil {
		return nil, err
	}
	for _, m := range history {
		if m.ID == id {
			return h.reference(m, threadID), nil
		}
	}
	return nil, ErrReplyTarget
}

func (h *Harness) reference(m store.Message, threadID string) *store.MessageReference {
	ref := &store.MessageReference{ID: m.ID, BotID: m.BotID, Author: m.From, Text: clip(m.Text, 600)}
	if ref.Text == "" && len(m.Attachments) > 0 {
		label := "[图片] "
		if m.Attachments[0].MIME == driver.FileMIME {
			label = "[文件] "
		}
		ref.Text = label + clip(m.Attachments[0].Name, 100)
	}
	if ref.Text == "" && len(m.Tools) > 0 {
		ref.Text = "[工具] " + clip(m.Tools[0], 100)
	}
	if m.Role != "user" && ref.BotID == "" && threadID != "" {
		// Older private transcripts may predate speaker IDs.
		if thread, err := h.Store.Thread(threadID); err == nil {
			ref.BotID = thread.BotID
		}
	}
	if ref.Author == "" && ref.BotID != "" {
		if b, err := h.Bot(ref.BotID); err == nil {
			ref.Author = b.Name
		} else {
			ref.Author = ref.BotID
		}
	}
	return ref
}

// messageText grounds both fresh and resumed model sessions in the quote,
// including when the original message predates context compaction.
func messageText(m store.Message) string {
	text := m.Text
	for i, a := range m.Attachments {
		if a.MIME == driver.FileMIME {
			text += fmt.Sprintf("\n[文件 %q · message_id=%s index=%d]", a.Name, m.ID, i)
		}
	}
	if m.ReplyTo == nil {
		return text
	}
	author := m.ReplyTo.Author
	if author == "" {
		author = "User"
	}
	return fmt.Sprintf("In reply to %s: %q\n\n%s", author, strings.TrimSpace(m.ReplyTo.Text), text)
}
