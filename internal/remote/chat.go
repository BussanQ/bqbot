package remote

import (
	"bqbot/internal/computer"
	"bqbot/internal/driver"
	"bqbot/internal/harness"
	"bqbot/internal/store"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// PartnerProfile contains the fields editable in the paired partner configuration form.
type PartnerProfile struct {
	Name    string `json:"name"`
	Avatar  string `json:"avatar"`
	Engine  string `json:"engine"`
	Model   string `json:"model"`
	Effort  string `json:"effort"`
	Persona string `json:"persona"`
}

type PartnerEngine struct {
	Name      string         `json:"name"`
	Available bool           `json:"available"`
	Models    []driver.Model `json:"models"`
}

type PartnerConfig struct {
	Profile  PartnerProfile  `json:"profile"`
	Revision string          `json:"revision"`
	Engines  []PartnerEngine `json:"engines"`
}

// chatBackend accepts the same conversation operations from paired web and mobile clients.
type chatBackend interface {
	Backend
	PartnerConfig(string) (PartnerConfig, error)
	Computers() ([]store.ComputerConfig, error)
	HostStatus() (computer.HostStatus, error)
	SavePartnerConfig(string, string, PartnerProfile) error
	Rooms() ([]store.Room, error)
	SaveRoom(store.Room) error
	SubmitChat(string, string, harness.ChatInput) (store.Message, error)
	StopRun(scope, id, runID string) error
	StopRoom(string) error
	StopThread(string) error
	ConversationSnapshot(string, bool) (harness.Update, error)
	Providers() (store.ProviderState, error)
	UpdateProvider(store.ProviderChange) (store.ProviderState, error)
}

type streamBackend interface {
	Subscribe() (<-chan harness.Update, func())
}

var streamHeartbeat = 15 * time.Second

// Only return assignment and readiness information. Connection addresses,
// environment variable names and local driver errors stay on the desktop.
type computerAssignment struct {
	BotID    string `json:"bot_id"`
	Provider string `json:"provider"`
	Managed  bool   `json:"managed"`
	Enabled  bool   `json:"enabled"`
}

type computerOverview struct {
	Assignments []computerAssignment      `json:"assignments"`
	Available   bool                      `json:"available"`
	Running     bool                      `json:"running"`
	Permissions computer.PermissionStatus `json:"permissions"`
}

func readComputers(b chatBackend) (computerOverview, error) {
	var view computerOverview
	bots, err := b.Bots()
	if err != nil {
		return view, err
	}
	configs, err := b.Computers()
	if err != nil {
		return view, err
	}
	host, err := b.HostStatus()
	if err != nil {
		return view, err
	}
	view.Available, view.Running, view.Permissions = host.Available, host.Running, host.Permissions
	view.Assignments = make([]computerAssignment, 0, len(configs))
	for _, c := range configs {
		if !slices.ContainsFunc(bots, func(bot store.Bot) bool { return bot.ID == c.BotID }) {
			continue
		}
		view.Assignments = append(view.Assignments, computerAssignment{
			BotID: c.BotID, Provider: c.Provider, Managed: c.Managed,
			Enabled: c.Enabled && (c.Provider != "host" || c.HostConsent),
		})
	}
	return view, nil
}

type chatDirectory struct {
	Workspace bool                      `json:"workspace,omitempty"`
	Members   map[string]string         `json:"member_names,omitempty"`
	Bots      []store.Bot               `json:"bots"`
	Rooms     []store.Room              `json:"rooms"`
	Threads   map[string][]store.Thread `json:"threads"`
	Providers bool                      `json:"providers"`
	CanCreate bool                      `json:"can_create"`
}

func directory(b chatBackend) (chatDirectory, error) {
	d := chatDirectory{Workspace: true, Bots: []store.Bot{}, Rooms: []store.Room{}, Threads: map[string][]store.Thread{}, Providers: true, CanCreate: true}
	bots, err := b.Bots()
	if err != nil {
		return d, err
	}
	for _, bot := range bots {
		d.Bots = append(d.Bots, store.Bot{ID: bot.ID, Name: bot.Name, Avatar: bot.Avatar, Engine: bot.Engine, Model: bot.Model, Primary: bot.Primary})
	}
	d.Members = map[string]string{}
	rooms, err := b.Rooms()
	if err != nil {
		return d, err
	}
	for _, room := range rooms {
		for _, bot := range bots {
			if slices.Contains(room.Members, bot.ID) {
				d.Members[bot.ID] = bot.Name
			}
		}
		d.Rooms = append(d.Rooms, store.Room{ID: room.ID, Name: room.Name, Members: room.Members, LeadID: room.LeadID, ReplyMode: room.ReplyMode})
	}
	return d, nil
}

// Resolve the room or the partner’s own chat thread on every request.
func hasConversation(b chatBackend, scope, id, bot string) (bool, error) {
	switch scope {
	case "room":
		rooms, err := b.Rooms()
		return slices.ContainsFunc(rooms, func(room store.Room) bool { return room.ID == id }), err
	case "thread":
		allowed, err := hasBot(b, bot)
		if err != nil || !allowed {
			return false, err
		}
		return id == bot, nil
	}
	return false, nil
}

type chatView struct {
	OlderBefore     string          `json:"older_before,omitempty"`
	Pending         []store.Message `json:"pending"`
	WaitingApproval bool            `json:"waiting_approval,omitempty"`
	ID              string          `json:"id"`
	BotID           string          `json:"bot_id,omitempty"`
	RoomID          string          `json:"room_id,omitempty"`
	Messages        []store.Message `json:"messages"`
	Busy            bool            `json:"busy"`
	Running         int             `json:"running"`
	ActiveReplies   []string        `json:"active_replies,omitempty"`
	ActiveMembers   []string        `json:"active_members,omitempty"`
	Answering       string          `json:"answering,omitempty"`
	Phase           string          `json:"phase,omitempty"`
	ActiveSince     time.Time       `json:"active_since,omitempty"`
	ElapsedMs       *int64          `json:"elapsed_ms,omitempty"`
	Queued          int             `json:"queued"`
	Error           string          `json:"error,omitempty"`
}

type chatStreamUpdate struct {
	RunID         string         `json:"run_id,omitempty"`
	Busy          bool           `json:"busy"`
	Running       int            `json:"running"`
	Queued        int            `json:"queued"`
	ActiveMembers []string       `json:"active_members,omitempty"`
	Answering     string         `json:"answering,omitempty"`
	Phase         string         `json:"phase,omitempty"`
	ActiveSince   time.Time      `json:"active_since,omitempty"`
	ElapsedMs     *int64         `json:"elapsed_ms,omitempty"`
	User          *store.Message `json:"user,omitempty"`
	QueuedUser    *store.Message `json:"queued_user,omitempty"`
	Reply         *store.Message `json:"reply,omitempty"`
	ReplyID       string         `json:"reply_id,omitempty"`
	ReplyDelta    string         `json:"reply_delta,omitempty"`
	Error         string         `json:"error,omitempty"`
}

func elapsedMs(activeSince time.Time) *int64 {
	if activeSince.IsZero() {
		return nil
	}
	ms := max(int64(0), time.Since(activeSince).Milliseconds())
	return &ms
}

// Only the public chat fields pass through the device gateway.
func publicMessage(m store.Message) store.Message {
	return store.Message{
		ID: m.ID, BotID: m.BotID, At: m.At, Role: m.Role, Text: m.Text,
		From: m.From, ReplyTo: m.ReplyTo, RequestID: m.RequestID, Attachments: m.Attachments,
	}
}

func decoratePublicMessage(m store.Message, fallbackBotID string) store.Message {
	pub := publicMessage(m)
	if pub.BotID == "" && pub.Role != "user" {
		pub.BotID = fallbackBotID
	}
	return pub
}

func publicMessages(messages []store.Message) []store.Message {
	out := make([]store.Message, 0, len(messages))
	for _, m := range messages {
		out = append(out, publicMessage(m))
	}
	return out
}

func conversation(b chatBackend, scope, id, bot, before string) (chatView, error) {
	c, _, err := conversationWithSeq(b, scope, id, bot, before)
	return c, err
}

func conversationWithSeq(b chatBackend, scope, id, bot, before string) (chatView, uint64, error) {
	c := chatView{ID: id, BotID: bot}
	if scope == "room" {
		c.RoomID = id
		c.ID = "room:" + id
		c.BotID = ""
	}
	u, err := b.ConversationSnapshot(id, scope == "room")
	if err != nil {
		return c, 0, err
	}
	c.Busy = u.Busy
	c.WaitingApproval = len(u.Approvals) > 0
	c.Queued, c.Running = u.Queued, u.Running
	c.ActiveMembers = slices.Clone(u.ActiveMembers)
	c.Answering = u.Answering
	c.Phase = u.Phase
	if u.Busy && !u.ActiveSince.IsZero() {
		c.ActiveSince = u.ActiveSince
	}
	for _, reply := range u.LiveReplies {
		c.ActiveReplies = append(c.ActiveReplies, reply.ID)
	}
	msgs := u.Messages
	if before != "" {
		end := slices.IndexFunc(msgs, func(m store.Message) bool { return m.ID == before })
		if end < 0 {
			return c, 0, fmt.Errorf("找不到历史消息位置，请刷新对话")
		}
		msgs = msgs[:end]
	}
	if len(msgs) > 200 {
		msgs = msgs[len(msgs)-200:]
		c.OlderBefore = msgs[0].ID
	}
	c.Messages = publicMessages(msgs)
	c.Pending = publicMessages(u.QueuedMessages)
	return c, u.Sequence, nil
}

func matchesConversationUpdate(scope, id string, u harness.Update) bool {
	if scope == "room" {
		return u.RoomID == id
	}
	if u.RoomID != "" {
		return false
	}
	if u.ThreadID != "" {
		return u.ThreadID == id
	}
	return u.BotID == id
}

func isCoalesceableTextUpdate(u harness.Update) bool {
	return !u.Metadata && !u.Sync && !u.Done &&
		u.User == nil && u.QueuedUser == nil &&
		u.Approval == nil && u.ResolvedApproval == "" &&
		u.Error == "" && u.Event != nil && u.Event.Kind == driver.EvText &&
		u.Reply != nil && u.RunID != ""
}

func (g *Gateway) serveConversationEvents(w http.ResponseWriter, r *http.Request, b chatBackend, deviceKey, scope, id, bot string) {
	sb, ok := b.(streamBackend)
	if !ok {
		reject(w, http.StatusNotImplemented)
		return
	}
	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	unregister, status := g.registerStream(deviceKey, cancel)
	if status != 0 {
		reject(w, status)
		return
	}
	defer unregister()

	ch, unsubscribe := sb.Subscribe()
	defer unsubscribe()

	view, lastSeq, err := conversationWithSeq(b, scope, id, bot, "")
	if err != nil {
		respond(w, 400, map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	emit := func(kind string, v any) bool {
		data, err := json.Marshal(v)
		if err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data); err != nil {
			return false
		}
		if err = rc.Flush(); err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Time{})
		return true
	}

	lastReplyText := map[string]string{}
	lastReplyAttach := map[string]int{}
	lastBusy, lastRunning, lastQueued := false, 0, 0
	lastPhase, lastAnswering := "", ""
	var lastActiveSince time.Time
	var lastActiveMembers []string
	seedFromView := func(v chatView) {
		clear(lastReplyText)
		clear(lastReplyAttach)
		active := make(map[string]struct{}, len(v.ActiveReplies))
		for _, rid := range v.ActiveReplies {
			active[rid] = struct{}{}
		}
		for _, m := range v.Messages {
			if _, ok := active[m.ID]; ok {
				lastReplyText[m.ID] = m.Text
				lastReplyAttach[m.ID] = len(m.Attachments)
			}
		}
		lastBusy, lastRunning, lastQueued = v.Busy, v.Running, v.Queued
		lastPhase, lastAnswering = v.Phase, v.Answering
		lastActiveSince = v.ActiveSince
		lastActiveMembers = slices.Clone(v.ActiveMembers)
	}
	syncSnapshot := func(errText string) bool {
		v, seq, err := conversationWithSeq(b, scope, id, bot, "")
		if err != nil {
			return false
		}
		if seq > lastSeq {
			lastSeq = seq
		}
		v.Error = errText
		seedFromView(v)
		if v.Busy && !v.ActiveSince.IsZero() {
			v.ElapsedMs = elapsedMs(v.ActiveSince)
		}
		return emit("snapshot", v)
	}

	seedFromView(view)
	if view.Busy && !view.ActiveSince.IsZero() {
		view.ElapsedMs = elapsedMs(view.ActiveSince)
	}
	if !emit("snapshot", view) {
		return
	}

	ticker := time.NewTicker(streamHeartbeat)
	defer ticker.Stop()

	var pending *harness.Update
	for {
		var u harness.Update
		chClosed := false
		if pending != nil {
			u = *pending
			pending = nil
		} else {
			select {
			case <-streamCtx.Done():
				return
			case next, ok := <-ch:
				if !ok {
					return
				}
				u = next
			case <-ticker.C:
				if !g.sessionActive(deviceKey) {
					return
				}
				_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
					return
				}
				if rc.Flush() != nil {
					return
				}
				_ = rc.SetWriteDeadline(time.Time{})
				continue
			}
		}

		if u.Sequence > 0 && u.Sequence <= lastSeq {
			continue
		}
		if u.Metadata {
			if u.Sequence > lastSeq {
				lastSeq = u.Sequence
			}
			allowed, err := hasConversation(b, scope, id, bot)
			if err != nil || !allowed {
				return
			}
			if dir, err := directory(b); err == nil {
				if !emit("directory", dir) {
					return
				}
			}
			continue
		}
		if scope == "thread" && u.RoomID == "" && u.ThreadID != "" && u.ThreadID != id {
			if u.ApprovalChat == id && (u.Approval != nil || u.ResolvedApproval != "") {
				if u.Sequence > lastSeq {
					lastSeq = u.Sequence
				}
				if !syncSnapshot("") {
					return
				}
			}
			continue
		}
		if !matchesConversationUpdate(scope, id, u) {
			continue
		}
		if u.Sequence > lastSeq {
			lastSeq = u.Sequence
		}
		if u.Sync || u.Done || u.Approval != nil || u.ResolvedApproval != "" {
			if !syncSnapshot(u.Error) {
				return
			}
			continue
		}

		if isCoalesceableTextUpdate(u) {
		coalesce:
			for {
				select {
				case next, ok := <-ch:
					if !ok {
						chClosed = true
						break coalesce
					}
					if next.Sequence > 0 && next.Sequence <= lastSeq {
						continue
					}
					if matchesConversationUpdate(scope, id, next) && isCoalesceableTextUpdate(next) &&
						next.RunID == u.RunID &&
						next.Busy == u.Busy && next.Running == u.Running && next.Queued == u.Queued &&
						next.Phase == u.Phase && next.Answering == u.Answering &&
						next.ActiveSince.Equal(u.ActiveSince) && slices.Equal(next.ActiveMembers, u.ActiveMembers) &&
						len(next.Reply.Attachments) == len(u.Reply.Attachments) {
						u = next
						if u.Sequence > lastSeq {
							lastSeq = u.Sequence
						}
						continue
					}
					cp := next
					pending = &cp
					break coalesce
				default:
					break coalesce
				}
			}
		}

		out := chatStreamUpdate{
			RunID:         u.RunID,
			Busy:          u.Busy,
			Running:       u.Running,
			Queued:        u.Queued,
			ActiveMembers: slices.Clone(u.ActiveMembers),
			Answering:     u.Answering,
			Phase:         u.Phase,
			Error:         u.Error,
		}
		if u.Busy && !u.ActiveSince.IsZero() {
			out.ActiveSince = u.ActiveSince
			out.ElapsedMs = elapsedMs(u.ActiveSince)
		}
		if u.User != nil {
			m := decoratePublicMessage(*u.User, u.BotID)
			out.User = &m
		}
		if u.QueuedUser != nil {
			m := decoratePublicMessage(*u.QueuedUser, u.BotID)
			out.QueuedUser = &m
		}
		if u.Reply != nil {
			pub := decoratePublicMessage(*u.Reply, u.BotID)
			prev, hasPrev := lastReplyText[pub.ID]
			prevAttach := lastReplyAttach[pub.ID]
			if hasPrev && len(pub.Attachments) == prevAttach && strings.HasPrefix(pub.Text, prev) {
				if delta := pub.Text[len(prev):]; delta != "" {
					out.ReplyID = pub.ID
					out.ReplyDelta = delta
					lastReplyText[pub.ID] = pub.Text
				}
			} else {
				out.Reply = &pub
				lastReplyText[pub.ID] = pub.Text
				lastReplyAttach[pub.ID] = len(pub.Attachments)
			}
		}
		if out.User == nil && out.QueuedUser == nil && out.Reply == nil && out.ReplyDelta == "" && out.Error == "" &&
			out.Busy == lastBusy && out.Running == lastRunning && out.Queued == lastQueued &&
			out.Phase == lastPhase && out.Answering == lastAnswering &&
			out.ActiveSince.Equal(lastActiveSince) && slices.Equal(out.ActiveMembers, lastActiveMembers) {
			if chClosed {
				return
			}
			continue
		}
		lastBusy, lastRunning, lastQueued = out.Busy, out.Running, out.Queued
		lastPhase, lastAnswering = out.Phase, out.Answering
		lastActiveSince = out.ActiveSince
		lastActiveMembers = slices.Clone(out.ActiveMembers)
		if !emit("update", out) {
			return
		}
		if chClosed {
			return
		}
	}
}

func (g *Gateway) chatAPI(w http.ResponseWriter, r *http.Request, deviceKey string) {
	b, ok := g.backend.(chatBackend)
	if !ok {
		reject(w, 503)
		return
	}
	var result any
	var err error
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/directory":
		result, err = directory(b)
	case r.Method == "GET" && r.URL.Path == "/api/computers":
		result, err = readComputers(b)
		if err != nil {
			reject(w, 502)
			return
		}
	case r.URL.Path == "/api/partner-config" && r.Method == "GET":
		result, err = b.PartnerConfig(r.URL.Query().Get("bot"))
	case r.URL.Path == "/api/partner-config" && r.Method == "POST":
		var in struct {
			Revision string `json:"revision"`
			Profile  struct {
				PartnerProfile
				LegacyMode json.RawMessage `json:"approval_mode,omitempty"`
			} `json:"profile"`
		}
		if !decodeLimit(w, r, &in, 7<<20) {
			return
		}
		err = b.SavePartnerConfig(r.URL.Query().Get("bot"), in.Revision, in.Profile.PartnerProfile)
	case r.URL.Path == "/api/providers" && (r.Method == "GET" || r.Method == "POST"):
		if r.Method == "GET" {
			result, err = b.Providers()
		} else {
			var in store.ProviderChange
			if !decode(w, r, &in) {
				return
			}
			result, err = b.UpdateProvider(in)
		}
	case r.Method == "POST" && r.URL.Path == "/api/rooms":
		var in struct {
			Name         string   `json:"name"`
			Members      []string `json:"members"`
			LeadID       string   `json:"lead_id"`
			ReplyMode    string   `json:"reply_mode"`
			Instructions string   `json:"instructions"`
		}
		if !decodeLimit(w, r, &in, 256<<10) {
			return
		}
		room := store.Room{ID: store.NewID(), Name: in.Name, Members: in.Members, LeadID: in.LeadID, ReplyMode: in.ReplyMode, Instructions: in.Instructions}
		err = b.SaveRoom(room)
		result = map[string]string{"id": room.ID}
	case (r.Method == "GET" && (r.URL.Path == "/api/conversation" || r.URL.Path == "/api/conversation/events")) || (r.Method == "POST" && (r.URL.Path == "/api/messages" || r.URL.Path == "/api/stop")):
		q := r.URL.Query()
		scope, id, bot := q.Get("scope"), q.Get("id"), q.Get("bot")
		allowed, e := hasConversation(b, scope, id, bot)
		if e != nil {
			reject(w, 502)
			return
		}
		if !allowed {
			reject(w, 403)
			return
		}
		switch r.URL.Path {
		case "/api/conversation/events":
			g.serveConversationEvents(w, r, b, deviceKey, scope, id, bot)
			return
		case "/api/conversation":
			var view chatView
			view, err = conversation(b, scope, id, bot, q.Get("before"))
			if err == nil {
				stable, e := json.Marshal(view)
				if e != nil {
					reject(w, 500)
					return
				}
				tag := fmt.Sprintf(`"%x"`, sha256.Sum256(stable))
				w.Header().Set("ETag", tag)
				if r.Header.Get("If-None-Match") == tag {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				payload := stable
				if view.Busy && !view.ActiveSince.IsZero() {
					view.ElapsedMs = elapsedMs(view.ActiveSince)
					payload, e = json.Marshal(view)
					if e != nil {
						reject(w, 500)
						return
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(payload)
				return
			}
		case "/api/stop":
			var in struct {
				RunID string `json:"run_id"`
			}
			if !decodeLimit(w, r, &in, 4096) {
				return
			}
			if in.RunID != "" {
				err = b.StopRun(scope, id, in.RunID)
			} else if scope == "room" {
				err = b.StopRoom(id)
			} else {
				err = b.StopThread(id)
			}
		case "/api/messages":
			var in harness.ChatInput
			if !decodeLimit(w, r, &in, 18<<20) {
				return
			}
			var m store.Message
			m, err = b.SubmitChat(scope, id, in)
			result = map[string]string{"id": m.ID}
		}
	default:
		reject(w, 404)
		return
	}
	if err != nil {
		respond(w, 400, map[string]string{"error": err.Error()})
		return
	}
	respond(w, 200, result)
}
