package harness

import (
	"bqbot/internal/store"
	"slices"
	"sort"
	"time"
)

// FullSnapshot reconciles visible private chats and channels at
// one runtime sequence, including idle persisted replies and pending approvals.
func (h *Harness) FullSnapshot() ([]Update, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	bots, err := h.Store.Bots()
	if err != nil {
		return nil, err
	}
	var updates []Update
	for _, b := range bots {
		thread, e := h.Store.Thread(b.ID)
		if e != nil {
			return nil, e
		}
		messages, e := h.Store.ThreadTranscript(b.ID)
		if e != nil {
			return nil, e
		}
		u := Update{BotID: b.ID, Bot: &b, ThreadID: b.ID, Thread: &thread, Sync: true, Sequence: h.sequence, Messages: messages}
		h.snapshotWorkLocked(&u, func(t *turn) bool { return t.thread.ID == b.ID && t.roomID == "" })
		h.addDelegatedApprovalsLocked(&u, b.ID)
		updates = append(updates, u)
	}
	rooms, err := h.Store.Rooms()
	if err != nil {
		return nil, err
	}
	for _, room := range rooms {
		messages, e := h.Store.RoomTranscript(room.ID)
		if e != nil {
			return nil, e
		}
		roomCopy := room
		allMessages := append([]store.Message(nil), messages...)
		var queued []store.Message
		queuedTurns := 0
		running := 0
		var activeSince, queueSince time.Time
		phase := ""
		var activeMembers []string
		seenMember := map[string]bool{}
		// Every room snapshot projection carries all partial replies, so consumers
		// replacing a room transcript cannot lose another concurrent speaker.
		for _, t := range h.running {
			if t.roomID == room.ID {
				running++
				if t.bot.ID != "" && !seenMember[t.bot.ID] {
					seenMember[t.bot.ID] = true
					activeMembers = append(activeMembers, t.bot.ID)
				}
				if p := t.effectivePhase(false, ""); phaseRank(p) > phaseRank(phase) {
					phase = p
				}
				if at := t.activeTime(); !at.IsZero() && (activeSince.IsZero() || at.Before(activeSince)) {
					activeSince = at
				}
				if reply := t.visibleReply(); reply != nil {
					allMessages = append(allMessages, *reply)
				}
				if !t.recorded && t.hasPublicInput() {
					allMessages = append(allMessages, *clone(t.user))
				}
			}
		}
		for _, b := range bots {
			for _, t := range h.queues[b.ID] {
				if t.roomID == room.ID {
					queuedTurns++
					if at := t.queueTime(); !at.IsZero() && (queueSince.IsZero() || at.Before(queueSince)) {
						queueSince = at
					}
					if t.hasPublicInput() {
						queued = append(queued, *clone(t.user))
					}
				}
			}
		}
		sort.Strings(activeMembers)
		u := Update{RoomID: room.ID, Room: &roomCopy, Sync: true, Sequence: h.sequence, Messages: allMessages, Running: running, Busy: running != 0 || queuedTurns > 0, Queued: queuedTurns, QueuedMessages: queued, ActiveMembers: activeMembers}
		if running > 0 {
			u.Phase = phase
			u.ActiveSince = activeSince
		} else if queuedTurns > 0 {
			u.Phase = PhaseQueued
			u.ActiveSince = queueSince
		}
		// A channel can have several active speakers. Each active reply gets its own
		// update so one speaker cannot overwrite another during reconciliation.
		updates = append(updates, u)
		for _, b := range bots {
			v := Update{BotID: b.ID, RoomID: room.ID, Room: &roomCopy, Messages: messages, Sync: true, Sequence: h.sequence}
			h.snapshotWorkLocked(&v, func(t *turn) bool { return t.bot.ID == b.ID && t.roomID == room.ID })
			if v.Busy || v.Queued > 0 {
				v.Messages = allMessages
				v.QueuedMessages = queued
				v.Queued = queuedTurns
				v.Busy = running != 0 || queuedTurns > 0
				v.Running = running
				v.Phase = u.Phase
				v.ActiveSince = u.ActiveSince
				v.ActiveMembers = slices.Clone(u.ActiveMembers)
				updates = append(updates, v)
			}
		}
	}
	return updates, nil
}
func (h *Harness) snapshotWorkLocked(u *Update, match func(*turn) bool) {
	var activeSince, queueSince time.Time
	phase := ""
	var activeMembers []string
	seenMember := map[string]bool{}
	for _, t := range h.running {
		if !match(t) {
			continue
		}
		u.ThreadID = t.thread.ID
		u.Busy = true
		u.ActiveMember = t.roomID != ""
		if t.roomID != "" && t.bot.ID != "" && !seenMember[t.bot.ID] {
			seenMember[t.bot.ID] = true
			activeMembers = append(activeMembers, t.bot.ID)
		}
		if p := t.effectivePhase(false, ""); phaseRank(p) > phaseRank(phase) {
			phase = p
		}
		if at := t.activeTime(); !at.IsZero() && (activeSince.IsZero() || at.Before(activeSince)) {
			activeSince = at
		}
		u.Answering = t.askerName
		u.Running++
		if reply := t.visibleReply(); reply != nil {
			u.LiveReplies = append(u.LiveReplies, *reply)
		}
		if !t.recorded && t.hasPublicInput() {
			u.Messages = append(u.Messages, *clone(t.user))
		}
		for _, p := range t.pending {
			req := p.request
			req.Options = append([]string(nil), req.Options...)
			u.Approvals = append(u.Approvals, req)
		}
	}
	slices.SortFunc(u.LiveReplies, func(a, b store.Message) int { return a.At.Compare(b.At) })
	if len(u.LiveReplies) == 1 {
		u.Reply = clone(u.LiveReplies[0])
	}
	for _, q := range h.queues {
		for _, t := range q {
			if match(t) {
				u.Busy = true
				u.Queued++
				if at := t.queueTime(); !at.IsZero() && (queueSince.IsZero() || at.Before(queueSince)) {
					queueSince = at
				}
				if t.hasPublicInput() {
					u.QueuedMessages = append(u.QueuedMessages, *clone(t.user))
				}
			}
		}
	}
	sort.Strings(activeMembers)
	u.ActiveMembers = activeMembers
	if u.Running > 0 {
		u.Phase = phase
		u.ActiveSince = activeSince
	} else if u.Queued > 0 {
		u.Phase = PhaseQueued
		u.ActiveSince = queueSince
	}
}

// Delegations can need a human decision after the originating turn finishes.
func (h *Harness) addDelegatedApprovalsLocked(u *Update, chat string) {
	added := false
	for _, t := range h.running {
		if t.originChat != chat || t.thread.ID == chat || t.roomID != "" {
			continue
		}
		for _, p := range t.pending {
			req := p.request
			req.Options = slices.Clone(req.Options)
			u.Approvals = append(u.Approvals, req)
			added = true
		}
	}
	if added && u.Busy {
		u.Phase = PhaseWaiting
	}
}

// ConversationSnapshot reads the persisted messages, partial replies and queue
// for one chat at the same point in time as the running turns.
func (h *Harness) ConversationSnapshot(id string, room bool) (Update, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var u Update
	var err error
	u.Sequence = h.sequence
	if room {
		u.RoomID = id
		u.Messages, err = h.Store.RoomTranscript(id)
	} else {
		u.ThreadID = id
		u.Messages, err = h.Store.ThreadTranscript(id)
	}
	if err != nil {
		return u, err
	}
	matches := func(t *turn) bool {
		if room {
			return t.roomID == id
		}
		return t.roomID == "" && t.thread.ID == id
	}
	h.snapshotWorkLocked(&u, matches)
	if !room {
		h.addDelegatedApprovalsLocked(&u, id)
	}
	u.Messages = append(u.Messages, u.LiveReplies...)
	// A room's concurrently running turns can refer to the same user message.
	seen := make(map[string]bool, len(u.Messages))
	u.Messages = slices.DeleteFunc(u.Messages, func(m store.Message) bool {
		if m.ID == "" {
			return false
		}
		if seen[m.ID] {
			return true
		}
		seen[m.ID] = true
		return false
	})
	slices.SortStableFunc(u.Messages, func(a, b store.Message) int { return a.At.Compare(b.At) })
	return u, nil
}
