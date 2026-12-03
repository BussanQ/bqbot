package harness

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

// CreateThread creates an internal execution context for a headless task.
func (h *Harness) CreateThread(botID, title string) (store.Thread, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.deleting[botID] {
		return store.Thread{}, errors.New("bot is closing")
	}
	if _, err := h.Bot(botID); err != nil {
		return store.Thread{}, err
	}
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 256 || strings.IndexFunc(title, unicode.IsControl) >= 0 {
		return store.Thread{}, errors.New("invalid thread title")
	}
	thread := store.Thread{ID: store.NewID(), BotID: botID, Title: title, Kind: "task", Created: time.Now()}
	if err := h.Store.SaveThread(thread); err != nil {
		return store.Thread{}, err
	}
	thread, err := h.Store.Thread(thread.ID)
	if err != nil {
		return store.Thread{}, err
	}
	h.metadataLocked(Update{BotID: botID, ThreadID: thread.ID, Thread: &thread})
	return thread, nil
}

// SendThread starts work in this conversation, keeping steering within its target.
func (h *Harness) SendThread(id, text string, attachments []driver.Attachment, mode string) (store.Message, error) {
	return h.SubmitThread(id, ChatInput{Text: text, Attachments: attachments, Mode: mode})
}

// SubmitThread resolves a private reply target and admits the message for queueing or steering.
func (h *Harness) SubmitThread(id string, in ChatInput) (store.Message, error) {
	if in.Mode != "" && in.Mode != "queue" && in.Mode != "steer" {
		return store.Message{}, errors.New("unknown submit mode")
	}
	if err := validateAttachments(in.Attachments); err != nil {
		return store.Message{}, err
	}
	text := strings.TrimSpace(in.Text)
	if len(text) > 1<<20 || (text == "" && len(in.Attachments) == 0) {
		return store.Message{}, errors.New("empty or oversized message")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	thread, err := h.Store.Thread(id)
	if err != nil {
		return store.Message{}, err
	}
	if thread.Closed || h.closingScopes[id] {
		return store.Message{}, errors.New("thread is closed")
	}
	if thread.RoomID != "" {
		return store.Message{}, errors.New("send to the channel instead of its internal thread")
	}
	bot, err := h.Bot(thread.BotID)
	if err != nil {
		return store.Message{}, err
	}
	if h.closed || h.deleting[bot.ID] {
		return store.Message{}, errors.New("bot is closing")
	}
	d := h.Drivers[bot.Engine]
	if d == nil {
		return store.Message{}, errors.New("engine is unavailable")
	}
	ref, err := h.resolveReplyLocked(id, "", in.ReplyTo)
	if err != nil {
		return store.Message{}, err
	}
	user := store.Message{ID: store.NewID(), Role: "user", Text: text, ReplyTo: ref, ThreadID: id, Attachments: append([]driver.Attachment(nil), in.Attachments...), At: time.Now()}
	var current *turn
	if in.Mode == "steer" {
		for _, active := range h.running {
			if active.thread.ID != id || active.roomID != "" {
				continue
			}
			if current != nil {
				return store.Message{}, errors.New("有多项任务正在处理，请引用目标消息发送")
			}
			current = active
		}
	}
	if current != nil && current.asker == "" && current.ctx.Err() == nil && current.prepared && current.bot.Engine == bot.Engine && len(in.Attachments) == 0 && len(h.queues[bot.ID]) == 0 {
		if driver.SupportsSteering(d) && len(current.steer) < cap(current.steer) {
			if err := h.record(current, user); err != nil {
				return store.Message{}, err
			}
			if err := h.publishLocked(current, Update{BotID: bot.ID, User: clone(user), Busy: true}); err != nil {
				return store.Message{}, err
			}
			current.steer <- messageText(user)
			return user, nil
		}
	}
	t := newTurn(context.Background(), bot, user, nil)
	t.thread = thread
	t.serial = in.Mode == "queue" || in.Mode == "steer"
	t.recordOnAdmit = !t.serial
	if err := h.enqueueLocked(t); err != nil {
		return store.Message{}, err
	}
	return user, nil
}

// StopRun stops one request and its delegated work. Other requests in the
// same private chat or group can continue running.
func (h *Harness) StopRun(id string, room bool, runID string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	task := h.running[runID]
	if task == nil || (room && task.roomID != id) || (!room && (task.roomID != "" || task.thread.ID != id)) {
		return errors.New("这项任务已结束或属于其他对话")
	}
	matches := func(t *turn) bool { return t != nil && (t == task || task.round != nil && task.round == t.round) }
	h.cancelJobsLocked(func(j *asyncJob) bool { return matches(j.source) || matches(j.target) || matches(j.wake) })
	for _, q := range h.queues {
		for _, t := range append([]*turn(nil), q...) {
			if matches(t) {
				h.cancelQueuedLocked(t)
			}
		}
	}
	for _, t := range h.running {
		if matches(t) {
			t.cancel()
			h.cancelApprovalsLocked(t)
		}
	}
	h.startRoomHeadsLocked()
	return nil
}

// StopThread cancels this conversation and any outstanding delegated work.
func (h *Harness) StopThread(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cancelScopeLocked(id)
}
func (h *Harness) cancelScopeLocked(id string) []<-chan struct{} {
	waits := h.cancelJobsLocked(func(j *asyncJob) bool {
		return j.threadID == id || j.roomID == id || j.target.thread.ID == id || j.target.roomID == id
	})
	waits = append(waits, h.cancelRoutesLocked(func(r *roomRoute) bool { return r.room.ID == id })...)
	for _, t := range h.running {
		if t.thread.ID == id || t.roomID == id {
			t.cancel()
			h.cancelApprovalsLocked(t)
			waits = append(waits, t.done)
		}
	}
	for _, q := range h.queues {
		for _, t := range append([]*turn(nil), q...) {
			if t.thread.ID == id || t.roomID == id {
				h.cancelQueuedLocked(t)
			}
		}
	}
	h.startRoomHeadsLocked()
	return waits
}
func (h *Harness) CloseThread(id string) error {
	h.mu.Lock()
	thread, err := h.Store.Thread(id)
	if err != nil {
		h.mu.Unlock()
		return err
	}
	if thread.ID == thread.BotID {
		h.mu.Unlock()
		return errors.New("cannot close main conversation")
	}
	if h.closingScopes[id] {
		h.mu.Unlock()
		return errors.New("thread is closing")
	}
	h.closingScopes[id] = true
	waits := h.cancelScopeLocked(id)
	h.mu.Unlock()
	for _, done := range waits {
		<-done
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	err = h.Store.CloseThread(id)
	delete(h.closingScopes, id)
	if err == nil {
		h.metadataLocked(Update{BotID: thread.BotID, ThreadID: id, RoomID: thread.RoomID})
	}
	return err
}
func (h *Harness) CompactThread(id string) (store.Thread, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	thread, err := h.Store.Thread(id)
	if err != nil {
		return thread, err
	}
	if thread.RoomID != "" {
		return thread, errors.New("channel context cannot be compacted as a private thread")
	}
	if h.closingScopes[id] {
		return thread, ErrBusy
	}
	for _, t := range h.running {
		if t.thread.ID == id {
			return thread, ErrBusy
		}
	}
	for _, q := range h.queues {
		for _, t := range q {
			if t.thread.ID == id {
				return thread, ErrBusy
			}
		}
	}
	thread, err = h.Store.CompactThread(id)
	if err == nil {
		h.metadataLocked(Update{BotID: thread.BotID, ThreadID: id, Thread: &thread})
	}
	return thread, err
}

// NotifyMetadata tells connected clients to refresh their conversation lists.
func (h *Harness) NotifyMetadata(botID, threadID, roomID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.metadataLocked(Update{BotID: botID, ThreadID: threadID, RoomID: roomID})
}
func (h *Harness) metadataLocked(u Update) {
	h.sequence++
	u.Sequence = h.sequence
	u.Metadata = true
	h.broadcastLocked(u)
}
