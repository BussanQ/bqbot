package remote

import (
	"bqbot/internal/harness"
	"bqbot/internal/store"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
)

// chatBackend accepts the same conversation operations from paired web and mobile clients.
type chatBackend interface {
	Backend
	Rooms() ([]store.Room, error)
	Threads(string) ([]store.Thread, error)
	CreateThread(string, string) (store.Thread, error)
	SubmitChat(string, string, harness.ChatInput) (store.Message, error)
	StopRoom(string) error
	StopThread(string) error
	ConversationSnapshot(string, bool) (harness.Update, error)
	Providers() (store.ProviderState, error)
	UpdateProvider(store.ProviderChange) (store.ProviderState, error)
}

type chatDirectory struct {
	Members   map[string]string         `json:"member_names,omitempty"`
	Bots      []store.Bot               `json:"bots"`
	Rooms     []store.Room              `json:"rooms"`
	Threads   map[string][]store.Thread `json:"threads"`
	Providers bool                      `json:"providers"`
	CanCreate bool                      `json:"can_create"`
}

func (s session) directory(b chatBackend) (chatDirectory, error) {
	d := chatDirectory{Bots: []store.Bot{}, Rooms: []store.Room{}, Threads: map[string][]store.Thread{}, Providers: s.providers, CanCreate: s.threads}
	bots, err := b.Bots()
	if err != nil {
		return d, err
	}
	for _, bot := range bots {
		if !s.bots[bot.ID] {
			continue
		}
		d.Bots = append(d.Bots, store.Bot{ID: bot.ID, Name: bot.Name, Avatar: bot.Avatar, Engine: bot.Engine, Model: bot.Model, Primary: bot.Primary})
		if s.threads {
			list, err := b.Threads(bot.ID)
			if err != nil {
				return d, err
			}
			for _, t := range list {
				if t.RoomID == "" && t.AskerID == "" {
					d.Threads[bot.ID] = append(d.Threads[bot.ID], store.Thread{ID: t.ID, BotID: bot.ID, Title: t.Title, Closed: t.Closed})
				}
			}
		}
	}
	if len(s.rooms) > 0 {
		d.Members = map[string]string{}
		rooms, err := b.Rooms()
		if err != nil {
			return d, err
		}
		for _, room := range rooms {
			if s.rooms[room.ID] {
				for _, bot := range bots {
					if slices.Contains(room.Members, bot.ID) {
						d.Members[bot.ID] = bot.Name
					}
				}
				d.Rooms = append(d.Rooms, store.Room{ID: room.ID, Name: room.Name, Members: room.Members, LeadID: room.LeadID, ReplyMode: room.ReplyMode})
			}
		}
	}
	return d, nil
}

// Check membership on every request, including sends to a captured conversation.
func (s session) permits(b chatBackend, scope, id, bot string) (bool, error) {
	switch scope {
	case "room":
		return s.rooms[id], nil
	case "thread":
		if !s.bots[bot] {
			return false, nil
		}
		if id == bot {
			return true, nil
		}
		if !s.threads {
			return false, nil
		}
		threads, err := b.Threads(bot)
		return slices.ContainsFunc(threads, func(t store.Thread) bool { return t.ID == id && t.BotID == bot && t.AskerID == "" && t.RoomID == "" }), err
	}
	return false, nil
}

type chatView struct {
	Pending         []store.Message `json:"pending"`
	WaitingApproval bool            `json:"waiting_approval,omitempty"`
	ID              string          `json:"id"`
	BotID           string          `json:"bot_id,omitempty"`
	RoomID          string          `json:"room_id,omitempty"`
	Messages        []store.Message `json:"messages"`
	Busy            bool            `json:"busy"`
	Queued          int             `json:"queued"`
}

func conversation(b chatBackend, scope, id, bot string) (chatView, error) {
	c := chatView{ID: id, BotID: bot}
	if scope == "room" {
		c.RoomID = id
		c.ID = "room:" + id
		c.BotID = ""
	}
	u, err := b.ConversationSnapshot(id, scope == "room")
	if err != nil {
		return c, err
	}
	c.Busy = u.Busy
	c.WaitingApproval = len(u.Approvals) > 0
	c.Queued = u.Queued
	msgs := u.Messages
	if len(msgs) > 200 {
		msgs = msgs[len(msgs)-200:]
	}
	// Only the public chat fields pass through the device gateway.
	public := func(messages []store.Message) []store.Message {
		out := make([]store.Message, 0, len(messages))
		for _, m := range messages {
			out = append(out, store.Message{ID: m.ID, BotID: m.BotID, At: m.At, Role: m.Role, Text: m.Text, From: m.From, ReplyTo: m.ReplyTo, Attachments: m.Attachments})
		}
		return out
	}
	c.Messages = public(msgs)
	c.Pending = public(u.QueuedMessages)
	return c, nil
}

func (g *Gateway) chatAPI(w http.ResponseWriter, r *http.Request, s session) {
	b, ok := g.backend.(chatBackend)
	if !ok {
		reject(w, 503)
		return
	}
	var result any
	var err error
	switch {
	case r.Method == "GET" && r.URL.Path == "/api/directory":
		result, err = s.directory(b)
	case r.URL.Path == "/api/providers" && (r.Method == "GET" || r.Method == "POST"):
		if !s.providers {
			reject(w, 403)
			return
		}
		if r.Method == "GET" {
			result, err = b.Providers()
		} else {
			var in store.ProviderChange
			if !decode(w, r, &in) {
				return
			}
			result, err = b.UpdateProvider(in)
		}
	case r.Method == "POST" && r.URL.Path == "/api/threads":
		var in struct {
			Bot   string `json:"bot"`
			Title string `json:"title"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !s.threads || !s.bots[in.Bot] {
			reject(w, 403)
			return
		}
		var t store.Thread
		t, err = b.CreateThread(in.Bot, in.Title)
		result = map[string]string{"id": t.ID}
	case (r.Method == "GET" && r.URL.Path == "/api/conversation") || (r.Method == "POST" && (r.URL.Path == "/api/messages" || r.URL.Path == "/api/stop")):
		q := r.URL.Query()
		scope, id, bot := q.Get("scope"), q.Get("id"), q.Get("bot")
		allowed, e := s.permits(b, scope, id, bot)
		if e != nil {
			reject(w, 502)
			return
		}
		if !allowed {
			reject(w, 403)
			return
		}
		switch r.URL.Path {
		case "/api/conversation":
			result, err = conversation(b, scope, id, bot)
			if err == nil {
				payload, e := json.Marshal(result)
				if e != nil {
					reject(w, 500)
					return
				}
				tag := fmt.Sprintf(`"%x"`, sha256.Sum256(payload))
				w.Header().Set("ETag", tag)
				if r.Header.Get("If-None-Match") == tag {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(payload)
				return
			}
		case "/api/stop":
			if scope == "room" {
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
