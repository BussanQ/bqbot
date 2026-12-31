// Package harness schedules turns and mediates permissions and durable events.
package harness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"bqbot/internal/computer"
	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

// Conversation turn phases exposed in runtime updates and snapshots.
const (
	PhaseQueued     = "queued"
	PhaseWorking    = "working"
	PhaseThinking   = "thinking"
	PhaseTool       = "tool"
	PhaseResponding = "responding"
	PhaseWaiting    = "waiting"
)

// Update is the service-facing runtime event, routed by ThreadID or RoomID.
type Update struct {
	ApprovalChat     string                `json:"approval_chat,omitempty"` // private chat that initiated a delegation
	LiveReplies      []store.Message       `json:"live_replies,omitempty"`
	Running          int                   `json:"running,omitempty"` // active tasks in the addressed conversation
	RunID            string                `json:"run_id,omitempty"`  // each live reply has a stable ID
	ThreadID         string                `json:"thread_id,omitempty"`
	RoomID           string                `json:"room_id,omitempty"`
	Thread           *store.Thread         `json:"thread,omitempty"`
	Room             *store.Room           `json:"room,omitempty"`
	Metadata         bool                  `json:"metadata,omitempty"`
	Sequence         uint64                `json:"sequence,omitempty"`
	Sync             bool                  `json:"sync,omitempty"`
	Bot              *store.Bot            `json:"bot,omitempty"`
	Messages         []store.Message       `json:"messages,omitempty"`
	QueuedMessages   []store.Message       `json:"queued_messages,omitempty"`
	Approvals        []driver.InputRequest `json:"approvals,omitempty"`
	BotID            string                `json:"bot_id"`
	Reply            *store.Message        `json:"reply,omitempty"`
	User             *store.Message        `json:"user,omitempty"`
	Busy             bool                  `json:"busy"`
	ActiveMember     bool                  `json:"active_member,omitempty"`  // BotID is currently running in this room
	ActiveMembers    []string              `json:"active_members,omitempty"` // sorted bot IDs currently running in this room
	Answering        string                `json:"answering,omitempty"`
	Phase            string                `json:"phase,omitempty"`
	ActiveSince      time.Time             `json:"active_since,omitempty"`
	Done             bool                  `json:"done"`
	Error            string                `json:"error,omitempty"`
	Err              error                 `json:"-"`
	Approval         *driver.InputRequest  `json:"approval,omitempty"`
	ResolvedApproval string                `json:"resolved_approval,omitempty"`
	Event            *driver.Event         `json:"event,omitempty"`
	Decision         *driver.InputReply    `json:"decision,omitempty"`
	QueuedUser       *store.Message        `json:"queued_user,omitempty"`
	Queued           int                   `json:"queued"`
}

// Harness runs turns. Configure Drivers and OnUpdate before submitting work;
// use Subscribe for concurrently attaching and detaching consumers.
type Harness struct {
	// Host is configured before admitting work, only by the owning desktop.
	Host          *computer.Host
	Store         *store.Store
	Drivers       map[string]driver.Driver
	OnUpdate      func(Update)
	mu            sync.Mutex
	running       map[string]*turn // keyed by reply ID; a bot can have several live turns
	queues        map[string][]*turn
	deleting      map[string]bool
	subscribers   map[*subscription]bool
	legacy        *subscription
	hand          *handoff
	closed        bool
	sequence      uint64
	closingScopes map[string]bool
	jobs          map[*asyncJob]bool
	routing       map[*roomRoute]bool
	roomTurns     map[*roomRound][]*turn
}

func New(st *store.Store, drivers ...driver.Driver) *Harness {
	h := &Harness{Store: st, Drivers: map[string]driver.Driver{}, running: map[string]*turn{}, queues: map[string][]*turn{}, deleting: map[string]bool{}, subscribers: map[*subscription]bool{}, closingScopes: map[string]bool{}, jobs: map[*asyncJob]bool{}, routing: map[*roomRoute]bool{}, roomTurns: map[*roomRound][]*turn{}}
	for _, d := range drivers {
		h.Drivers[d.Name()] = d
	}
	return h
}

// ErrBusy remains for callers that used the phase-one API. Submit now queues.
var ErrBusy = errors.New("the bot is still answering")

type turn struct {
	serial                    bool // explicit legacy queue mode
	detached                  bool // concurrent turns rebuild from the transcript instead of sharing a native cursor
	external                  *externalGroup
	consult                   bool
	ancestors                 []string
	chain                     *coordinationChain
	delivery                  *asyncJob
	reportDetails             string
	thread                    store.Thread
	roomID                    string
	roomUserRecorded          bool
	addressed                 bool // the person explicitly addressed this member on the initial room turn
	round                     *roomRound
	revisit                   bool
	job                       *asyncJob
	wake                      bool
	dispatched                int
	awaitingRoomAnswer        bool
	roomReports               []*asyncJob
	roomReceipts              map[mcp.AssignmentRequest]assignmentReceipt
	bot                       store.Bot
	depth                     int
	asker, askerName          string
	originChat, originMessage string
	ctx                       context.Context
	requestCtx                context.Context
	cancel                    context.CancelFunc
	done                      chan struct{}
	result                    store.Message
	err                       error
	reply                     store.Message
	toolIndexes               map[string]int // provider call ID to Tools index; -1 for calls handled by bqbot
	user                      store.Message
	text                      strings.Builder
	brk                       bool
	cursorValue               string
	output                    bool
	recordOnAdmit             bool
	recorded                  bool
	prepared                  bool
	computerKey               string
	workspaceUse              *computerAccess
	takeover                  *workspaceTakeover // guarded by Harness.mu
	pending                   map[string]*pendingInput
	inputIDs                  map[string]bool
	steer                     chan string
	waiting                   map[*turn]bool
	phase                     string
	queuedAt                  time.Time
	startedAt                 time.Time
}

const maxActivePerBot = 4

func (h *Harness) Busy(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.activeCountLocked(id) != 0
}

func (h *Harness) activeCountLocked(bot string) int {
	count := 0
	for _, t := range h.running {
		if t.bot.ID == bot {
			count++
		}
	}
	return count
}

// Bot returns the latest persisted bot, including session cursors.
func (h *Harness) Bot(id string) (store.Bot, error) {
	bots, err := h.Store.Bots()
	if err != nil {
		return store.Bot{}, err
	}
	for _, b := range bots {
		if b.ID == id {
			return b, nil
		}
	}
	return store.Bot{}, fmt.Errorf("bot %q not found", id)
}

// Send admits an independent task in the bot's private chat.
func (h *Harness) Send(bot store.Bot, text string) (store.Message, error) {
	return h.Submit(bot, text, nil, "")
}

// Submit starts an independent task by default. Explicit queue and steer
// requests preserve their ordering and steering semantics.
func (h *Harness) Submit(bot store.Bot, text string, attachments []driver.Attachment, mode string) (store.Message, error) {
	return h.SendThread(bot.ID, text, attachments, mode)
}

func newTurn(parent context.Context, bot store.Bot, user store.Message, from *turn) *turn {
	ctx, cancel := context.WithCancel(parent)
	t := &turn{bot: bot, user: user, ctx: ctx, cancel: cancel, done: make(chan struct{}), pending: map[string]*pendingInput{}, inputIDs: map[string]bool{}, steer: make(chan string, 32), waiting: map[*turn]bool{}, reply: store.Message{ID: store.NewID(), RequestID: user.ID, Role: "assistant", At: time.Now()}}
	if from != nil {
		t.originChat, t.originMessage = from.originChat, from.originMessage
		if from.roomID == "" && from.thread.ID == from.bot.ID && t.originChat == "" {
			t.originChat, t.originMessage = from.bot.ID, from.reply.RequestID
		}
		if from.roomID != "" {
			t.reply.RequestID = from.reply.RequestID
			t.user.RequestID = from.reply.RequestID
		}
		t.ancestors = append(append([]string{}, from.ancestors...), from.bot.ID)
		t.chain = from.chain
		t.consult = from.consult
		t.depth = from.depth + 1
		t.asker = from.bot.ID
		t.askerName = from.bot.Name
		t.user.From = from.bot.Name
		t.user.BotID = from.bot.ID
		t.user.ToBotID = bot.ID
	}
	return t
}

// enqueueLocked serializes queue admission and its durable event.
func (h *Harness) enqueueLocked(t *turn) error {
	id := t.bot.ID
	if t.thread.ID == "" {
		var err error
		if t.asker != "" {
			t.thread, err = h.Store.HandoffThread(id, t.asker)
		} else {
			t.thread, err = h.Store.Thread(id)
		}
		if err != nil {
			t.cancel()
			return err
		}
	}
	t.user.ThreadID, t.reply.ThreadID = t.thread.ID, t.thread.ID
	t.reply.BotID = id
	if t.roomID != "" {
		t.reply.From = t.bot.Name
	}
	if t.thread.Closed || h.closingScopes[t.thread.ID] || h.closingScopes[t.roomID] {
		t.cancel()
		return errors.New("conversation is closing")
	}
	if h.closed || h.deleting[id] || h.deleting[t.asker] {
		t.cancel()
		return errors.New("bot is closing")
	}
	if t.round == nil && h.Drivers[t.bot.Engine] == nil {
		t.cancel()
		return fmt.Errorf("engine %q is not available", t.bot.Engine)
	}
	if t.round != nil {
		h.roomTurns[t.round] = append(h.roomTurns[t.round], t)
	}
	t.queuedAt = time.Now()
	h.queues[id] = append(h.queues[id], t)
	queued := Update{BotID: id, Busy: true}
	if t.hasPublicInput() {
		queued.QueuedUser = clone(t.user)
	}
	err := h.publishLocked(t, queued)
	if err == nil && t.recordOnAdmit {
		// Commit human inputs in admission order, before workers race to start.
		err = h.record(t, t.user)
		t.recorded = err == nil
	}
	if err != nil {
		h.queues[id] = h.queues[id][:len(h.queues[id])-1]
		h.removeRoomTurnLocked(t)
		t.cancel()
		h.publishLocked(t, Update{BotID: id, Err: err})
		return err
	}
	h.nextLocked(id)
	return nil
}

func (h *Harness) nextLocked(id string) {
	if h.closed {
		return
	}
	for len(h.queues[id]) > 0 {
		active := h.activeCountLocked(id)
		if active >= maxActivePerBot {
			return
		}
		// A member waiting for a peer must remain available for private work
		// and delegated questions, including questions from that peer.
		i := slices.IndexFunc(h.queues[id], func(t *turn) bool {
			if t.serial && active != 0 {
				return false
			}
			if t.delivery != nil {
				// Deliver a delegated result after the source and any previous
				// continuation of this task have committed their replies.
				for _, other := range h.running {
					if other.bot.ID == id && other.chain == t.chain {
						return false
					}
				}
			}
			return t.round == nil || h.roomTurns[t.round][0] == t
		})
		if i < 0 {
			return
		}
		t := h.queues[id][i]
		h.queues[id] = slices.Delete(h.queues[id], i, i+1)
		if err := t.contextErr(); err != nil {
			h.removeRoomTurnLocked(t)
			t.err = err
			t.cancel()
			h.publishLocked(t, Update{BotID: id, Busy: len(h.queues[id]) > 0})
			close(t.done)
			continue
		}
		for _, other := range h.running {
			if other.thread.ID == t.thread.ID && t.roomID == "" {
				t.detached, other.detached = true, true
				for _, task := range []*turn{other, t} {
					if task.reply.ReplyTo == nil && !task.wake && task.user.From == "" {
						task.reply.ReplyTo = h.reference(task.user, task.thread.ID)
					}
				}
			}
		}
		t.startedAt = time.Now()
		t.phase = PhaseWorking
		h.running[t.reply.ID] = t
		go h.run(t)
	}
	delete(h.queues, id)
}

// Stop cancels all active and queued work for the bot.
func (h *Harness) Stop(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopLocked(id)
	h.startRoomHeadsLocked()
}
func (h *Harness) stopLocked(id string) {
	h.cancelRoutesLocked(func(r *roomRoute) bool { return member(r.room, id) })
	h.cancelJobsLocked(func(j *asyncJob) bool { return j.botID == id || j.target.bot.ID == id })
	for _, t := range append([]*turn(nil), h.queues[id]...) {
		h.cancelQueuedLocked(t)
	}
	for _, t := range h.running {
		if t.bot.ID == id {
			t.cancel()
			h.cancelInputsLocked(t)
		}
	}
}
func (h *Harness) cancelQueuedLocked(t *turn) {
	q := h.queues[t.bot.ID]
	for i, candidate := range q {
		if candidate == t {
			h.queues[t.bot.ID] = append(q[:i], q[i+1:]...)
			h.removeRoomTurnLocked(t)
			t.cancel()
			t.err = context.Canceled
			u := Update{BotID: t.bot.ID, Done: t.recorded}
			if t.recorded {
				t.reply.Text = "*(stopped)*"
				t.err = errors.Join(t.err, h.record(t, t.reply))
				u.Reply = clone(t.reply)
			}
			if err := h.publishLocked(t, u); err != nil {
				t.err = err
			}
			close(t.done)
			return
		}
	}
}

// DeleteBot prevents admission, cancels and awaits all work involving the bot,
// then removes its data. No worker can recreate deleted transcripts afterward.
func (h *Harness) DeleteBot(id string) error {
	h.mu.Lock()
	if h.deleting[id] {
		h.mu.Unlock()
		return errors.New("bot is already being deleted")
	}
	h.deleting[id] = true
	waits := h.cancelJobsLocked(func(j *asyncJob) bool { return j.botID == id || j.target.bot.ID == id })
	waits = append(waits, h.cancelRoutesLocked(func(r *roomRoute) bool { return member(r.room, id) })...)
	for _, t := range h.running {
		if t.bot.ID == id || t.asker == id {
			t.cancel()
			h.cancelInputsLocked(t)
			waits = append(waits, t.done)
		}
	}
	for _, q := range h.queues {
		for _, t := range append([]*turn(nil), q...) {
			if t.bot.ID == id || t.asker == id {
				h.cancelQueuedLocked(t)
			}
		}
	}
	h.startRoomHeadsLocked()
	h.mu.Unlock()
	for _, done := range waits {
		<-done
	}
	err := h.Store.DeleteBot(id)
	h.mu.Lock()
	delete(h.deleting, id)
	h.metadataLocked(Update{BotID: id})
	h.mu.Unlock()
	return err
}

func (t *turn) contextErr() error {
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.requestCtx != nil {
		return t.requestCtx.Err()
	}
	return nil
}

func (t *turn) cursor() string { return t.thread.Cursor }
func (h *Harness) record(t *turn, m store.Message) error {
	if m.Role == "user" && !t.hasPublicInput() {
		return nil
	}
	if t.internalRoomWork() {
		reply := t.visibleReply()
		if reply == nil {
			return nil
		}
		m = *reply
	}
	m.ThreadID = t.thread.ID
	if m.Role != "user" {
		m.BotID = t.bot.ID
	}
	if t.roomID != "" {
		if m.Role != "user" {
			m.From = t.reply.From
		}
		return h.Store.AppendRoom(t.roomID, m)
	}
	return h.Store.AppendThread(t.thread.ID, m)
}
func (h *Harness) transcript(t *turn) ([]store.Message, error) {
	if t.roomID != "" {
		return h.Store.RoomTranscript(t.roomID)
	}
	return h.Store.ThreadTranscript(t.thread.ID)
}

func (h *Harness) note(t *turn, line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t.ctx.Err() != nil {
		return
	}
	t.reply.Tools = append(t.reply.Tools, line)
	t.output = true
	h.publishLocked(t, Update{BotID: t.bot.ID, Reply: t.visibleReply(), Busy: true})
}

func (h *Harness) run(t *turn) {
	in, revoke, err := h.prepare(t)
	if err == nil && t.asker == "" && t.thread.AskerID == "" && !t.wake {
		err = h.addChatRecall(t, &in)
	}
	if err == nil && t.bot.Engine == "bqbot" {
		in.Settings, err = h.Store.BuiltinProvider(in.Settings, true)
		if t.bot.ModelProvider != in.Settings.ProviderID {
			in.Model, in.Effort = "", ""
		}
	}
	var closeExternal func()
	if err == nil {
		var externalErr error
		closeExternal, externalErr = h.prepareExternal(t, &in)
		if closeExternal != nil {
			defer closeExternal()
		}
		err = externalErr
	}
	if revoke != nil {
		defer revoke()
	}
	if err == nil {
		d := h.Drivers[t.bot.Engine]
		emit := func(e driver.Event) { h.emit(t, e) }
		err = d.Run(t.ctx, in, emit)
		h.mu.Lock()
		retry := errors.Is(err, driver.ErrSessionExpired) && !t.output && t.err == nil && t.ctx.Err() == nil
		h.mu.Unlock()
		if retry {
			in.Cursor = ""
			h.mu.Lock()
			t.cursorValue = ""
			h.mu.Unlock()
			err = d.Run(t.ctx, in, emit)
		}
	}
	if revoke != nil {
		revoke()
	} // revoke before completion becomes observable
	if closeExternal != nil {
		closeExternal()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil {
		err = t.contextErr()
	}
	t.cancel()
	h.cancelInputsLocked(t)
	if t.err != nil {
		err = errors.Join(err, t.err)
	}
	if t.round != nil && t.reply.Text == "" && err == nil && !t.awaitingRoomAnswer {
		answer := strings.TrimSpace(t.text.String())
		if answer != roomPass && !slices.Contains(t.round.answers, answer) {
			t.reply.Text = answer
		}
	}
	stopped := errors.Is(err, context.Canceled) && t.err == nil
	if stopped {
		if t.reply.Text != "" {
			t.reply.Text += "\n\n"
		}
		t.reply.Text += "*(stopped)*"
		err = nil
	}
	if err != nil && t.reply.Text == "" {
		t.reply.Role = "error"
		t.reply.Text = err.Error()
	}
	for i, result := range t.reply.ToolResults {
		if result.Status == driver.ToolRunning {
			result.Status = driver.ToolUnconfirmed
			t.reply.ToolResults[i] = result
		}
	}
	if t.recorded && (t.reply.Text != "" || len(t.reply.Tools) > 0 || len(t.reply.Attachments) > 0) {
		err = errors.Join(err, h.record(t, t.reply))
	}
	if t.detached {
		t.cursorValue = ""
	}
	if t.roomID == "" && t.cursorValue != t.cursor() {
		err = errors.Join(err, h.Store.SaveThreadCursor(t.thread, t.cursorValue))
	}
	t.result = *clone(t.reply)
	if t.chain != nil && t.depth == 0 {
		t.chain.latest = t
	}
	t.err = err
	if stopped {
		t.err = context.Canceled
	}
	h.advanceDiscussionLocked(t)
	delete(h.running, t.reply.ID)
	if e := h.publishLocked(t, Update{BotID: t.bot.ID, Reply: t.visibleReply(), Done: true, Err: err, Busy: len(h.queues[t.bot.ID]) > 0}); e != nil {
		t.err = errors.Join(t.err, e)
	}
	h.completeJobLocked(t)
	h.deliverRoomReportsLocked(t)
	close(t.done)
	h.cleanCanceledJobsLocked()
	h.nextLocked(t.bot.ID)
	h.startRoomHeadsLocked()
}

func (h *Harness) prepare(t *turn) (driver.TurnInput, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var in driver.TurnInput
	// Refresh queued jobs so edits and the preceding turn's cursor take effect.
	if t.job != nil {
		t.job.assignment.Status = "running"
		if err := h.Store.SaveAssignment(t.job.assignment); err != nil {
			return in, nil, err
		}
	}
	b, err := h.Bot(t.bot.ID)
	if err != nil {
		return in, nil, err
	}
	t.bot = b
	thread, err := h.Store.Thread(t.thread.ID)
	if err != nil {
		return in, nil, err
	}
	if thread.Closed {
		return in, nil, errors.New("thread is closed")
	}
	t.thread = thread
	t.cursorValue = t.cursor()
	if err := t.contextErr(); err != nil {
		return in, nil, err
	}
	if t.roomID != "" {
		room, e := h.Store.Room(t.roomID)
		if e != nil {
			return in, nil, e
		}
		if !member(room, b.ID) {
			return in, nil, errors.New("bot is no longer a channel member")
		}
	}
	history, err := h.transcript(t)
	if err != nil {
		return in, nil, err
	}
	if !t.recorded {
		if err = h.record(t, t.user); err != nil {
			return in, nil, err
		}
		t.recorded = true
	} else if i := slices.IndexFunc(history, func(m store.Message) bool { return m.ID == t.user.ID }); i >= 0 {
		history = history[:i]
	}
	if t.round != nil {
		t.reply.At = time.Now()
	}
	started := Update{BotID: b.ID, Reply: t.visibleReply(), Busy: true}
	if t.hasPublicInput() {
		started.User = clone(t.user)
	}
	if err = h.publishLocked(t, started); err != nil {
		return in, nil, err
	}
	dir, err := h.Store.WorkDir(b.ID)
	if err != nil {
		return in, nil, err
	}
	if t.roomID != "" {
		dir, err = h.Store.RoomWorkDir(t.roomID)
		if err != nil {
			return in, nil, err
		}
	}
	settings, err := h.Store.Settings()
	if err != nil {
		return in, nil, err
	}
	in = driver.TurnInput{Text: messageText(t.user), Model: b.Model, Effort: b.Effort, Cursor: t.cursor(), Dir: dir, Settings: settings[b.Engine], Attachments: modelImages(t.user.Attachments), Steer: t.steer}
	in.CanAskUser = t.user.From == "" && !t.revisit
	if t.roomID != "" || t.detached {
		in.Cursor = ""
	}
	if t.detached && thread.Cursor != "" {
		if err := h.Store.SaveThreadCursor(thread, ""); err != nil {
			return in, nil, err
		}
	}
	if t.thread.Summary != "" && t.roomID == "" {
		in.History = append(in.History, driver.HistoryMessage{Role: "user", Text: "Earlier conversation summary:\n" + t.thread.Summary})
		for i, m := range history {
			if m.ID == t.thread.SummaryThrough {
				history = history[i+1:]
				break
			}
		}
	}
	if t.round != nil {
		history = discussionHistory(t, history, &in)
	}
	in.History = append(in.History, modelHistory(history, t, in.RoomReview)...)
	if t.asker != "" && !t.wake {
		audience := "Your answer goes back to " + t.askerName + ", not to the person."
		if t.roomID != "" && !t.internalRoomWork() {
			audience = "Answer the original question directly in the shared channel. Your reply is the answer the group will see."
		}
		in.Text = fmt.Sprintf("%s, another of the person's bots, asks you this. %s\n\n%s", t.askerName, audience, t.user.Text)
	}
	in.RequestInput = func(ctx context.Context, req driver.InputRequest) (driver.InputReply, error) {
		return h.requestInput(ctx, t, req)
	}
	var revoke func()
	if h.hand != nil && b.Engine != "openai" && t.depth <= 4 {
		in.MCP, revoke, err = h.hand.grant(t)
		if err != nil {
			return in, nil, err
		}
	}
	in.System = h.persona(b, in.MCP != nil)
	scope := t.thread.ID
	if t.roomID != "" {
		room, e := h.Store.Room(t.roomID)
		if e != nil {
			return in, revoke, e
		}
		in.System = h.persona(b, false) + "\n\nShared channel instructions:\n" + room.Instructions
		in.System += "\nChannel members:"
		for _, id := range room.Members {
			other, e := h.Bot(id)
			if e == nil {
				in.System += "\n- " + other.Name + " (@" + id + "): " + clip(other.Persona, 200)
			}
		}
		if t.round != nil {
			in.System += "\nThis conversation is shared with the room. Decide for yourself whether to respond as " + b.Name + ". Reply when addressed or when you have a useful contribution. Consider what others already said. When you have nothing to add, use no tools and output exactly " + roomPass + "."
			in.System += "\nYou may address another channel member by starting a reply with @ and their name or @{id}. When the problem is resolved, give the group the conclusion."
		}
		if t.addressed {
			in.System += "\nThe user addressed you first. When asked to involve a teammate, contact that channel member directly."
		}
		if in.MCP != nil {
			in.System += "\nUse ask_bot for a direct question to a channel member, including teammates named without @. Finish silently after acceptance. On an ordinary group question the teammate answers the group directly. For nested work, a batch, or an acceptance criterion, the reports return to the coordinating teammate for synthesis."
		}
		scope = t.roomID
	} else if b.Primary && t.thread.AskerID == "" && t.asker == "" {
		context, err := h.primaryContextLocked(b.ID)
		if err != nil {
			return in, revoke, err
		}
		in.System += context
	}
	if t.wake {
		source := t.delivery.source
		for source.delivery != nil {
			source = source.delivery.source
		}
		in.History = append(in.History, driver.HistoryMessage{Role: "user", Text: messageText(source.user) + "\n\nDelegation records:\n" + t.reportDetails, Attachments: modelImages(source.user.Attachments)})
		in.System += "\n" + handoffResultInstruction
	}
	memories, e := h.Store.RecallForTurn(b.ID, scope, t.user.Text)
	if e != nil {
		return in, revoke, e
	}
	for _, memory := range memories {
		in.System += "\nRecalled memory: " + memory.Text
	}
	if h.Drivers[b.Engine] == nil {
		return in, revoke, fmt.Errorf("engine %q is not available", b.Engine)
	}
	t.prepared = true
	return in, revoke, nil
}

func (h *Harness) emit(t *turn, e driver.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t.ctx.Err() != nil {
		return
	}
	switch e.Kind {
	case driver.EvSession:
		t.cursorValue = e.Cursor
	case driver.EvBreak:
		t.brk = t.text.Len() > 0
	case driver.EvThinking:
		if t.phase == PhaseThinking {
			return
		}
		t.phase = PhaseThinking
	case driver.EvText:
		if t.awaitingRoomAnswer {
			return
		}
		if e.Text != "" {
			t.output = true
		}
		if t.brk {
			t.text.WriteString("\n\n")
			t.brk = false
		}
		t.text.WriteString(e.Text)
		previous := t.reply.Text
		t.reply.Text = t.text.String()
		if t.round != nil && t.round.couldRepeat(t.reply.Text) {
			t.reply.Text = ""
			return
		}
		if t.reply.Text != "" || e.Text != "" {
			t.phase = PhaseResponding
		}
		if t.round != nil && previous == "" {
			e.Text = t.reply.Text // include any buffered prefix of an ordinary reply
		}
	case driver.EvTool, driver.EvToolResult, driver.EvToolDelta:
		t.output = true
		e.Output = driver.LimitToolOutput(e.Output)
		if !t.applyToolEvent(e) {
			return
		}
		if t.hasRunningTool() || (e.Kind == driver.EvTool && e.ToolID == "") {
			t.phase = PhaseTool
		} else if e.Kind == driver.EvToolResult {
			t.phase = PhaseThinking
		}
	}
	h.publishLocked(t, Update{BotID: t.bot.ID, Reply: t.visibleReply(), Busy: true, Event: &e})
}

func (t *turn) hasRunningTool() bool {
	for _, res := range t.reply.ToolResults {
		if res.Status == driver.ToolRunning {
			return true
		}
	}
	return false
}

// Delegation and external tools have their own harness events.
func handledTool(label string) bool {
	name, _, _ := strings.Cut(label, ":")
	tool, ok := strings.CutPrefix(name, mcp.ToolPrefix)
	if !ok {
		tool, ok = strings.CutPrefix(name, mcp.Server+".")
	}
	return ok && (tool == mcp.ToolAsk || tool == mcp.ToolCoordinate || mcp.IsTurnTool(tool))
}

func (t *turn) applyToolEvent(e driver.Event) bool {
	if e.ToolID == "" {
		// Older protocols may provide only a label. Never pair anonymous calls by name.
		if e.Kind != driver.EvTool || handledTool(e.Text) || e.Text == "" {
			return false
		}
		t.reply.Tools = append(t.reply.Tools, e.Text)
		return true
	}
	if t.toolIndexes == nil {
		t.toolIndexes = make(map[string]int)
	}
	i, known := t.toolIndexes[e.ToolID]
	if !known {
		if handledTool(e.Text) {
			t.toolIndexes[e.ToolID] = -1
			return false
		}
		i = len(t.reply.Tools)
		t.toolIndexes[e.ToolID] = i
		label := e.Text
		if label == "" {
			label = "工具"
		}
		t.reply.Tools = append(t.reply.Tools, label)
		if t.reply.ToolResults == nil {
			t.reply.ToolResults = make(map[int]store.ToolResult)
		}
	} else if i < 0 {
		return false
	}
	before := t.reply.ToolResults[i]
	after := before
	if after.Status == "" {
		after.Status = driver.ToolRunning
	}
	// A late progress notification must not reopen a finished call.
	if before.Status != "" && before.Status != driver.ToolRunning && (e.Status == driver.ToolRunning || e.Kind == driver.EvToolDelta) {
		return false
	}
	if e.Status != "" {
		after.Status = e.Status
	}
	if e.Kind == driver.EvToolDelta {
		after.Output = driver.AppendToolOutput(after.Output, e.Output)
	} else if e.Output != "" {
		after.Output = e.Output
	}
	renamed := e.Text != "" && t.reply.Tools[i] == "工具"
	if renamed {
		t.reply.Tools[i] = e.Text
	}
	t.reply.ToolResults[i] = after
	return !known || before != after || renamed
}

// persona is the bot's system prompt. With handoff, it lists the other bots
// that can be asked.
func (h *Harness) persona(b store.Bot, handoff bool) string {
	s := "You are " + b.Name + ", one of the person's bots in the bqbot chat app."
	if p := strings.TrimSpace(b.Persona); p != "" {
		s += "\n\n" + p
	}
	if !handoff {
		return s
	}
	bots, _ := h.Store.Bots()
	var roster strings.Builder
	for _, o := range bots {
		if o.ID == b.ID {
			continue
		}
		roster.WriteString("\n- " + o.Name)
		if p := strings.TrimSpace(o.Persona); p != "" {
			roster.WriteString(": " + clip(p, 200))
		}
	}
	if roster.Len() == 0 {
		return s
	}
	prefix := mcp.ToolPrefix
	if b.Engine == "bqbot" {
		prefix = ""
	} // the built-in model sees the grant's MCP names directly
	return s + "\n\nThe person's other bots are below. When one of them is better placed to answer part of a request, " +
		"ask it with the " + prefix + mcp.ToolAsk + " tool, giving it the context it needs. The tool returns a receipt immediately; finish this turn without polling. You will be automatically resumed when the answer arrives. " + prefix + mcp.ToolList + " shows the current list." + roster.String()
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func clone(m store.Message) *store.Message {
	if m.ReplyTo != nil {
		ref := *m.ReplyTo
		m.ReplyTo = &ref
	}
	m.Tools = append([]string(nil), m.Tools...)
	m.ToolResults = maps.Clone(m.ToolResults)
	m.Attachments = append([]driver.Attachment(nil), m.Attachments...)
	return &m
}
