package harness

import (
	"context"
	"slices"
	"strings"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

const roomPass = "[[PASS]]"

// In addition to ordinary readings, allow a short exchange of explicit peer
// questions. All members share this budget for the originating user message.
const maxPeerFollowups = 4

type roomRound struct {
	hasReply  bool
	answers   []string
	followups int
}

// Hold only a streamed prefix shared with an earlier answer to this request.
// Once it differs, emit delivers the accumulated text as one normal update.
func (r *roomRound) couldRepeat(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(roomPass, text) {
		return true
	}
	return slices.ContainsFunc(r.answers, func(answer string) bool { return strings.HasPrefix(answer, text) })
}

func discussionHistory(t *turn, history []store.Message, in *driver.TurnInput) []store.Message {
	in.RoomReview = t.round.hasReply
	if in.RoomReview {
		in.Text = "Read the shared conversation above, including the replies to this message. Decide whether you have anything to add in the language of the conversation."
		if t.revisit {
			in.Text = "You have already considered this message. Read the new replies. Follow up only if they call for a response from you."
		}
		if ref := t.reply.ReplyTo; ref != nil {
			in.Text = "Your teammate " + ref.Author + " addressed you in the shared conversation: " + ref.Text + "\nAnswer their question using the original request and the work so far."
		}
		in.Attachments = nil // the triggering message keeps its attachments in history
	}
	// A newer user submission has its own round. Its members will receive
	// replies that were still being generated when that message arrived.
	trigger := slices.IndexFunc(history, func(m store.Message) bool { return m.ID == t.user.ID })
	if trigger < 0 {
		return history
	}
	tail := slices.DeleteFunc(history[trigger+1:], func(m store.Message) bool {
		return m.RequestID != t.user.ID
	})
	return history[:trigger+1+len(tail)]
}

func (h *Harness) removeRoomTurnLocked(t *turn) {
	if t.round == nil {
		return
	}
	q := h.roomTurns[t.round]
	if i := slices.Index(q, t); i >= 0 {
		q = slices.Delete(q, i, i+1)
	}
	if len(q) == 0 {
		delete(h.roomTurns, t.round)
	} else {
		h.roomTurns[t.round] = q
	}
}

func (h *Harness) startRoomHeadsLocked() {
	for _, q := range h.roomTurns {
		h.nextLocked(q[0].bot.ID)
	}
}

func (h *Harness) advanceDiscussionLocked(t *turn) {
	if t.round == nil {
		return
	}
	defer h.removeRoomTurnLocked(t)
	if t.err != nil || h.closed || h.closingScopes[t.roomID] {
		return
	}
	r := t.round
	text := strings.TrimSpace(t.reply.Text)
	if text != "" {
		r.hasReply = true
		r.answers = append(r.answers, text)
	}
	direct := strings.HasPrefix(text, "@") || strings.HasPrefix(text, "＠")
	if !direct || t.dispatched > 0 {
		return
	}
	room, err := h.Store.Room(t.roomID)
	if err != nil {
		h.publishLocked(t, Update{BotID: t.bot.ID, Err: err})
		return
	}
	enqueue := func(bot store.Bot, thread store.Thread, ref *store.MessageReference) {
		next := newTurn(context.Background(), bot, t.user, nil)
		next.roomID, next.thread, next.round = t.roomID, thread, r
		next.roomUserRecorded, next.revisit = true, true
		next.reply.ReplyTo = ref
		if err := h.enqueueLocked(next); err != nil {
			h.publishLocked(next, Update{BotID: next.bot.ID, Err: err})
		}
	}
	bots, err := h.Store.Bots()
	if err != nil {
		h.publishLocked(t, Update{BotID: t.bot.ID, Err: err})
		return
	}
	ids, err := parseRoomMentions(room, bots, text, true)
	if err != nil || len(ids) != 1 {
		return
	}
	id := ids[0]
	if id == t.bot.ID || h.deleting[id] {
		return
	}
	ref := h.reference(t.reply, t.thread.ID)
	for _, scheduled := range h.roomTurns[t.round] {
		if scheduled.round == r && scheduled.bot.ID == id {
			scheduled.reply.ReplyTo = ref
			return
		}
	}
	if r.followups < maxPeerFollowups {
		for _, bot := range bots {
			if bot.ID == id {
				thread, err := h.Store.RoomThread(t.roomID, id)
				if err != nil {
					h.publishLocked(t, Update{BotID: t.bot.ID, Err: err})
					return
				}
				r.followups++
				enqueue(bot, thread, ref)
				break
			}
		}
	}
}

// A member deciding to pass has no chat bubble, including during reconnect.
func (t *turn) visibleReply() *store.Message {
	if t.internalRoomWork() {
		// Deliver files produced for the group under their actual author's name.
		if len(t.reply.Attachments) == 0 {
			return nil
		}
		m := t.reply
		m.Text, m.Tools, m.ToolResults = "", nil, nil
		return clone(m)
	}
	if t.round != nil && t.reply.Text == "" && len(t.reply.Tools) == 0 && len(t.reply.Attachments) == 0 {
		return nil
	}
	return clone(t.reply)
}

func (t *turn) internalRoomWork() bool {
	return t.roomID != "" && t.job != nil && !t.job.directRoomReply
}

func (t *turn) hasPublicInput() bool {
	return !t.wake && !t.roomUserRecorded && !t.internalRoomWork()
}
