package harness

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

func TestPersonalAndGroupMemoryThroughTurnGrant(t *testing.T) {
	type activeTurn struct {
		in     driver.TurnInput
		finish chan struct{}
	}
	started := make(chan activeTurn, 2)
	r := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		turn := activeTurn{in: in, finish: make(chan struct{})}
		started <- turn
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-turn.finish:
			emit(driver.Event{Kind: driver.EvText, Text: "done"})
			return nil
		}
	}})
	ada := coordinationBot(t, r, "ada")
	bo := coordinationBot(t, r, "bo")
	ada.ApprovalMode = "full-auto"
	if err := r.h.SaveProfile(ada); err != nil {
		t.Fatal(err)
	}
	if err := r.h.SetPrimaryBot(ada.ID); err != nil {
		t.Fatal(err)
	}
	named, err := r.h.CreateThread(ada.ID, "Planning")
	if err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "room", Name: "Studio", Members: []string{ada.ID, bo.ID}, LeadID: bo.ID}
	if err := r.h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if err := r.st.SaveMemory(ada.ID, store.Memory{ID: "old-note", Text: "main thread only"}); err != nil {
		t.Fatal(err)
	}

	send := func(id, text string) activeTurn {
		t.Helper()
		in := ChatInput{Text: text}
		var err error
		if id == room.ID {
			_, err = r.h.SubmitRoom(id, in)
		} else {
			_, err = r.h.SubmitThread(id, in)
		}
		if err != nil {
			t.Fatal(err)
		}
		return receive(t, started)
	}
	grant := func(turn activeTurn) *mcp.HTTPBackend {
		t.Helper()
		backend, err := turnBackend(turn.in)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(turn.in.MCP.Tools, mcp.ToolMemory) {
			t.Fatal("missing memory tool in grant")
		}
		return backend
	}
	call := func(backend *mcp.HTTPBackend, args map[string]string) error {
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		_, err = backend.CallExternal(t.Context(), mcp.ToolMemory, raw)
		return err
	}
	notes := func(scope string) []store.Memory {
		t.Helper()
		rows, err := r.st.Memories(scope)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	privateScope := store.BotMemoryPrefix + ada.ID
	peer := send(bo.ID, "private teammate message")
	if _, err := r.h.SubmitThread(bo.ID, ChatInput{Text: "queued private message", Mode: "queue"}); err != nil {
		t.Fatal(err)
	}
	private := send(named.ID, "remember my format")
	if !strings.Contains(private.in.System, "BO: working, queued: 1") || strings.Contains(private.in.System, "private teammate message") || strings.Contains(private.in.System, "main thread only") {
		t.Fatalf("primary's private context: %s", private.in.System)
	}
	backend := grant(private)
	for range 2 {
		if err := call(backend, map[string]string{"operation": "save", "text": "personal format"}); err != nil {
			t.Fatal(err)
		}
	}
	own := notes(privateScope)
	if len(own) != 1 {
		t.Fatalf("repeated save: %+v", own)
	}
	id := own[0].ID
	if err := call(backend, map[string]string{"operation": "save", "id": id, "text": "revised personal format"}); err != nil {
		t.Fatal(err)
	}
	close(private.finish)
	close(peer.finish)
	queued := receive(t, started)
	close(queued.finish)
	waitJobs(t, r.h)
	if err := call(backend, map[string]string{"operation": "forget", "id": id}); err == nil {
		t.Fatal("expired grant wrote memory")
	}

	group := send(room.ID, "@ada remember our group format")
	if !strings.Contains(group.in.System, "revised personal format") || strings.Contains(group.in.System, "main thread only") || strings.Contains(group.in.System, "Current teammate activity") {
		t.Fatalf("group context: %s", group.in.System)
	}
	backend = grant(group)
	if err := call(backend, map[string]string{"operation": "save", "text": "shared format"}); err != nil {
		t.Fatal(err)
	}
	if err := call(backend, map[string]string{"operation": "forget", "id": id}); err == nil {
		t.Fatal("group erased personal note")
	}
	if err := call(backend, map[string]string{"operation": "list", "scope": privateScope}); err == nil {
		t.Fatal("group supplied another scope")
	}
	close(group.finish)
	waitJobs(t, r.h)
	if got := notes(room.ID); len(got) != 1 || got[0].Text != "shared format" {
		t.Fatal(got)
	}
	other := send(room.ID, "@bo check our format")
	if !strings.Contains(other.in.System, "shared format") || strings.Contains(other.in.System, "revised personal format") || strings.Contains(other.in.System, "main thread only") {
		t.Fatalf("another member's context: %s", other.in.System)
	}
	close(other.finish)
	waitJobs(t, r.h)
	main := send(ada.ID, "forget my preference")
	if !strings.Contains(main.in.System, "revised personal format") || !strings.Contains(main.in.System, "main thread only") || strings.Contains(main.in.System, "shared format") {
		t.Fatalf("main thread context: %s", main.in.System)
	}
	if err := call(grant(main), map[string]string{"operation": "forget", "id": id}); err != nil {
		t.Fatal(err)
	}
	close(main.finish)
	waitJobs(t, r.h)
	if len(notes(privateScope)) != 0 || len(notes(ada.ID)) != 1 || len(notes(room.ID)) != 1 {
		t.Fatal("forget changed another notebook")
	}
}
