package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

func TestProviderAppliedToPrivateAndRoomTurns(t *testing.T) {
	models := make(chan string, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		models <- body.Model
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"完成\"},\"finish_reason\":\"stop\"}]}\n\n")
	}))
	defer server.Close()
	h := testHarness(t, &driver.Builtin{})
	b := store.Bot{ID: "reader", Name: "Reader", Engine: "bqbot", Model: "legacy-pin"}
	if err := h.SaveProfile(b); err != nil {
		t.Fatal(err)
	}
	p := store.ProviderChange{Action: "save", Name: "Private", Preset: "custom", BaseURL: server.URL, Protocol: driver.ChatCompletions, Model: "private-default"}
	if _, err := h.Store.UpdateProvider(p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Send(b, "你好"); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, models); got != "private-default" {
		t.Fatal(got)
	}
	waitJobs(t, h)
	p.Model = "group-default"
	if _, err := h.Store.UpdateProvider(p); err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "study", Name: "Study", Members: []string{b.ID}, LeadID: b.ID, ReplyMode: "lead"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendRoom(room.ID, "你好", nil); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, models); got != "group-default" {
		t.Fatal(got)
	}
	waitJobs(t, h)
}

func TestThreadContextMemoryCompactionIsolation(t *testing.T) {
	inputs := make(chan driver.TurnInput, 8)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		inputs <- in
		emit(driver.Event{Kind: driver.EvSession, Cursor: "session-" + in.Text})
		emit(driver.Event{Kind: driver.EvText, Text: "answer"})
		return nil
	}})
	b := savedBot(t, h)
	a, err := h.CreateThread(b.ID, "A")
	if err != nil {
		t.Fatal(err)
	}
	other, err := h.CreateThread(b.ID, "B")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Store.SaveMemory(a.ID, store.Memory{ID: "memory", Text: "project secret for A"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		if err = h.Store.AppendThread(a.ID, store.Message{ID: fmt.Sprintf("m%d", i), Role: "user", Text: fmt.Sprintf("history %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	compact, err := h.CompactThread(a.ID)
	if err != nil || compact.Summary == "" || compact.SummaryThrough == "" {
		t.Fatalf("compact %+v %v", compact, err)
	}
	h.SendThread(a.ID, "project", nil, "")
	first := receive(t, inputs)
	eventually(t, func() bool { return !h.Busy(b.ID) })
	if first.Cursor != "" || len(first.History) != 13 || !strings.Contains(first.History[0].Text, compact.Summary) || !strings.Contains(first.System, "project secret for A") {
		t.Fatalf("context %+v", first)
	}
	h.SendThread(other.ID, "other", nil, "")
	second := receive(t, inputs)
	eventually(t, func() bool { return !h.Busy(b.ID) })
	if second.Cursor != "" || len(second.History) != 0 || strings.Contains(second.System, "secret") {
		t.Fatalf("thread context leak %+v", second)
	}
	h.SendThread(a.ID, "again", nil, "")
	third := receive(t, inputs)
	eventually(t, func() bool { return !h.Busy(b.ID) })
	if third.Cursor != "session-project" {
		t.Fatalf("thread session lost: %q", third.Cursor)
	}
	main, _ := h.Store.Transcript(b.ID)
	if len(main) != 0 {
		t.Fatal("named thread leaked into main")
	}
	all, err := h.FullSnapshot()
	if err != nil || len(all) != 1 || all[0].ThreadID != b.ID {
		t.Fatalf("snapshot %+v %v", all, err)
	}
	if err = h.CloseThread(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = h.SendThread(a.ID, "closed", nil, ""); err == nil {
		t.Fatal("closed thread accepted send")
	}
}

func TestRoomSharedContextMentionsAndIsolation(t *testing.T) {
	inputs := make(chan driver.TurnInput, 16)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		inputs <- in
		emit(driver.Event{Kind: driver.EvSession, Cursor: "room-session"})
		if in.RoomReview {
			emit(driver.Event{Kind: driver.EvText, Text: "[[PA"})
			emit(driver.Event{Kind: driver.EvText, Text: "SS]]"})
		} else {
			emit(driver.Event{Kind: driver.EvText, Text: "room reply"})
		}
		return nil
	}})
	a := savedBot(t, h)
	a.Name = "Ada"
	h.Store.SaveBot(a)
	b := store.Bot{ID: "bo", Name: "Bo", Engine: "test"}
	h.Store.SaveBot(b)
	room := store.Room{ID: "room", Name: "Team", Instructions: "shared rules", WorkDir: t.TempDir(), Members: []string{a.ID, b.ID}, LeadID: a.ID, ReplyMode: "lead"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	h.Store.SaveMemory(room.ID, store.Memory{ID: "memory", Text: "channel memory"})
	if _, err := h.SendRoom(room.ID, "hello", nil); err != nil {
		t.Fatal(err)
	}
	first := receive(t, inputs)
	waitJobs(t, h)
	if !strings.Contains(first.System, "shared rules") || !strings.Contains(first.System, "channel memory") || first.Dir != room.WorkDir {
		t.Fatalf("channel context %+v", first)
	}
	peer := receive(t, inputs)
	if !strings.Contains(peer.System, "You are Bo,") || len(peer.History) != 2 || peer.History[0].Text != "hello" || peer.History[1].Text != "Ada: room reply" {
		t.Fatalf("peer missed same-round history: %+v", peer)
	}
	cy := store.Bot{ID: "cy", Name: "Cy", Engine: "test"}
	if err := h.Store.SaveBot(cy); err != nil {
		t.Fatal(err)
	}
	room.Members = append(room.Members, cy.ID)
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendRoom(room.ID, "@Bo follow up", nil); err != nil {
		t.Fatal(err)
	}
	second := receive(t, inputs)
	waitJobs(t, h)
	if !strings.Contains(second.System, "You are Bo,") || second.Cursor != "" || len(second.History) != 2 || !strings.Contains(second.History[1].Text, "Ada: room reply") {
		t.Fatalf("shared history %+v", second)
	}
	if len(inputs) != 0 {
		t.Fatal("unmentioned member received a turn")
	}
	if _, err := h.SendRoom(room.ID, "请＠Ada、@Bo 共同回复", nil); err != nil {
		t.Fatal(err)
	}
	waitJobs(t, h)
	if len(inputs) != 2 {
		t.Fatalf("expected two mentioned members, got %d turns", len(inputs))
	}
	participants := make(map[string]bool)
	for range 2 {
		in := receive(t, inputs)
		for _, name := range []string{"Bo", "Ada"} {
			if strings.Contains(in.System, "You are "+name+",") {
				participants[name] = true
			}
		}
	}
	if !participants["Bo"] || !participants["Ada"] {
		t.Fatalf("wrong participants: %v", participants)
	}
	transcript, _ := h.Store.RoomTranscript(room.ID)
	if len(transcript) != 6 {
		t.Fatalf("duplicate shared entries: %+v", transcript)
	}
	for _, m := range transcript {
		if m.Role == "assistant" && (m.BotID == "" || m.ThreadID == "" || m.From == "") {
			t.Fatalf("missing speaker %+v", m)
		}
	}
	for _, id := range []string{a.ID, b.ID} {
		main, _ := h.Store.Transcript(id)
		if len(main) != 0 {
			t.Fatal("room leaked into main")
		}
	}
	if got, err := roomMentions(room, []store.Bot{a, b}, "email@Bo @Bob"); err != nil || len(got) != 0 {
		t.Fatalf("partial mention: %v", got)
	}
	snapshots, err := h.FullSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, u := range snapshots {
		if u.RoomID == room.ID && u.Room != nil && len(u.Messages) == 6 {
			found = true
		}
	}
	if !found {
		t.Fatal("room missing from snapshot")
	}
}

func TestAutoRouterLocalProviderAndFallback(t *testing.T) {
	var answer atomic.Value
	answer.Store(`{"bot_id":"bo"}`)
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer local-test-key" {
			t.Error("invalid decision request")
		}
		var req struct {
			Model    string
			Messages []map[string]string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != "local-model" {
			t.Error("invalid model body")
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer.Load().(string)}}}})
	}))
	defer srv.Close()
	t.Setenv("BQBOT_TEST_DECISION_KEY", "local-test-key")
	h := testHarness(t, &driver.Echo{})
	a := store.Bot{ID: "ada", Name: "Ada", Engine: "echo"}
	b := store.Bot{ID: "bo", Name: "Bo", Engine: "echo"}
	h.Store.SaveBot(a)
	h.Store.SaveBot(b)
	room := store.Room{ID: "room", Name: "Auto", Members: []string{a.ID, b.ID}, LeadID: a.ID, ReplyMode: "auto"}
	h.SaveRoom(room)
	h.Store.SaveDecisionSettings(store.DecisionSettings{BaseURL: srv.URL, APIKeyEnv: "BQBOT_TEST_DECISION_KEY", Model: "local-model"})
	for _, tc := range []struct{ response, text, want string }{{`{"bot_id":"bo"}`, "choose", b.ID}, {`{}`, "uncertain", a.ID}, {`{"bot_id":"stranger"}`, "unknown", a.ID}, {`not json`, "malformed", a.ID}, {`{"bot_id":"bo"}`, "@Ada mention", a.ID}} {
		answer.Store(tc.response)
		if _, err := h.SendRoom(room.ID, tc.text, nil); err != nil {
			t.Fatal(err)
		}
		waitJobs(t, h)
		msgs, _ := h.Store.RoomTranscript(room.ID)
		if msgs[len(msgs)-1].BotID != tc.want {
			t.Fatalf("route %s: %+v", tc.text, msgs[len(msgs)-1])
		}
	}
	if count.Load() != 4 {
		t.Fatalf("mentions invoked decision provider: %d", count.Load())
	}
	t.Setenv("BQBOT_TEST_DECISION_KEY", "")
	if got := h.routeRoom(room, []store.Bot{a, b}, "no key"); got != a.ID {
		t.Fatal(got)
	}
	t.Setenv("BQBOT_TEST_DECISION_KEY", "local-test-key")
	srv.Close()
	if got := h.routeRoom(room, []store.Bot{a, b}, "offline"); got != a.ID {
		t.Fatal(got)
	}
}

func TestAsyncReceiptBeforeTargetAndWakeOriginalThread(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	target := &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		started <- struct{}{}
		select {
		case <-release:
			emit(driver.Event{Kind: driver.EvText, Text: "target answer"})
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	r := newRig(t, &asker{}, target)
	a := r.bot("Ada", "asker", "")
	b := r.bot("Bo", "test", "")
	thread, err := r.h.CreateThread(a.ID, "Original")
	if err != nil {
		t.Fatal(err)
	}
	r.h.SendThread(thread.ID, "ask Bo question", nil, "")
	receipt := r.wait(a.ID)
	if receipt.ThreadID != thread.ID || !strings.Contains(receipt.Reply.Text, `"status":"accepted"`) {
		t.Fatalf("receipt %+v", receipt)
	}
	receive(t, started)
	if !r.h.Busy(b.ID) {
		t.Fatal("tool waited for completion")
	}
	close(release)
	waitJobs(t, r.h)
	transcript, _ := r.st.ThreadTranscript(thread.ID)
	if len(transcript) != 3 || !strings.Contains(transcript[2].Text, "target answer") {
		t.Fatalf("wake %+v", transcript)
	}
	main, _ := r.st.Transcript(a.ID)
	if len(main) != 0 {
		t.Fatal("woke main instead of original")
	}
}

func TestAsyncStopCloseDeleteSuppressWake(t *testing.T) {
	for _, action := range []string{"stop", "close", "delete-asker", "delete-target", "close-target", "close-harness"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan struct{}, 1)
			r := newRig(t, &asker{}, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
				started <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			}})
			a := r.bot("Ada", "asker", "")
			b := r.bot("Bo", "test", "")
			thread, _ := r.h.CreateThread(a.ID, "Original")
			r.h.SendThread(thread.ID, "ask Bo question", nil, "")
			r.wait(a.ID)
			receive(t, started)
			var err error
			switch action {
			case "stop":
				r.h.Stop(a.ID)
			case "close":
				err = r.h.CloseThread(thread.ID)
			case "delete-asker":
				err = r.h.DeleteBot(a.ID)
			case "delete-target":
				err = r.h.DeleteBot(b.ID)
			case "close-target":
				target, _ := r.st.HandoffThread(b.ID, a.ID)
				err = r.h.CloseThread(target.ID)
			case "close-harness":
				err = r.h.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			waitJobs(t, r.h)
			if action != "delete-asker" {
				msgs, e := r.st.ThreadTranscript(thread.ID)
				if e != nil || len(msgs) != 2 {
					t.Fatalf("unexpected wake: %+v %v", msgs, e)
				}
			}
		})
	}
}

func TestThreadDiscoveryGrantScope(t *testing.T) {
	grants := make(chan mcp.Grant, 1)
	release := make(chan struct{})
	d := &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		data, e := os.ReadFile(in.MCP.Args[1])
		if e != nil {
			return e
		}
		var g mcp.Grant
		if e = json.Unmarshal(data, &g); e != nil {
			return e
		}
		grants <- g
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	r := newRig(t, d)
	a := r.bot("Ada", "test", "")
	b := r.bot("Bo", "test", "")
	own, _ := r.h.CreateThread(a.ID, "own")
	other, _ := r.h.CreateThread(b.ID, "private")
	delegated, _ := r.st.HandoffThread(b.ID, a.ID)
	r.h.Send(a, "discover")
	g := receive(t, grants)
	client := &mcp.HTTPBackend{URL: g.URL, Token: g.Token}
	listed, err := client.ListThreads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(listed, own.ID) || !strings.Contains(listed, delegated.ID) || strings.Contains(listed, other.ID) {
		t.Fatalf("scope %s", listed)
	}
	if _, err = client.CloseThread(context.Background(), other.ID); err == nil {
		t.Fatal("closed another bot's private thread")
	}
	if _, err = client.CloseThread(context.Background(), a.ID); err == nil {
		t.Fatal("closed caller")
	}
	if _, err = client.CloseThread(context.Background(), own.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	r.wait(a.ID)
	if _, err = client.ListThreads(context.Background()); err == nil {
		t.Fatal("revoked grant still works")
	}
}

func TestCloseThreadRacesWithSendAndSnapshot(t *testing.T) {
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		<-ctx.Done()
		return ctx.Err()
	}})
	b := savedBot(t, h)
	thread, _ := h.CreateThread(b.ID, "race")
	h.SendThread(thread.ID, "first", nil, "")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				h.SendThread(thread.ID, "queued", nil, "")
				h.FullSnapshot()
			}
		}()
	}
	if err := h.CloseThread(thread.ID); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if h.Busy(b.ID) {
		t.Fatal("closed thread still running")
	}
	if _, err := h.SendThread(thread.ID, "late", nil, ""); err == nil {
		t.Fatal("closed thread accepted work")
	}
}

func TestAsyncFailureWakesOnce(t *testing.T) {
	r := newRig(t, &asker{}, &testDriver{run: func(context.Context, driver.TurnInput, func(driver.Event)) error { return errors.New("local failure") }})
	a := r.bot("Ada", "asker", "")
	r.bot("Bo", "test", "")
	r.h.Send(a, "ask Bo fail")
	waitJobs(t, r.h)
	msgs, _ := r.st.Transcript(a.ID)
	if len(msgs) != 3 || !strings.Contains(msgs[2].Text, "local failure") {
		t.Fatalf("failure wake %+v", msgs)
	}
}

func TestCloseAwaitsCanceledDelegation(t *testing.T) {
	for _, action := range []string{"close-thread", "delete-bot", "delete-room"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan struct{}, 4)
			canceled := make(chan struct{}, 4)
			release := make(chan struct{})
			r := newRig(t, &asker{}, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
				started <- struct{}{}
				<-ctx.Done()
				canceled <- struct{}{}
				<-release
				return ctx.Err()
			}})
			a := r.bot("Ada", "asker", "")
			b := r.bot("Bo", "test", "")
			thread, _ := r.h.CreateThread(a.ID, "origin")
			room := store.Room{ID: "room", Name: "Team", Members: []string{a.ID, b.ID}, LeadID: a.ID, ReplyMode: "lead"}
			if action == "delete-room" {
				if err := r.h.SaveRoom(room); err != nil {
					t.Fatal(err)
				}
				r.h.SendRoom(room.ID, "ask Bo question", nil)
			} else {
				r.h.SendThread(thread.ID, "ask Bo question", nil, "")
			}
			r.wait(a.ID)
			receive(t, started)
			finished := make(chan error, 1)
			go func() {
				switch action {
				case "close-thread":
					finished <- r.h.CloseThread(thread.ID)
				case "delete-bot":
					finished <- r.h.DeleteBot(a.ID)
				case "delete-room":
					finished <- r.h.DeleteRoom(room.ID)
				}
			}()
			receive(t, canceled)
			select {
			case err := <-finished:
				close(release)
				t.Fatalf("returned before target exited: %v", err)
			default:
			}
			close(release)
			if err := receive(t, finished); err != nil {
				t.Fatal(err)
			}
			waitJobs(t, r.h)
		})
	}
}

func TestRoomMemberRemovalCancelsQueuedAndRunningWork(t *testing.T) {
	starts := make(chan string, 4)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		starts <- in.System
		if strings.Contains(in.System, "You are Ada,") {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}})
	a := savedBot(t, h)
	a.Name = "Ada"
	h.Store.SaveBot(a)
	b := store.Bot{ID: "bo", Name: "Bo", Engine: "test"}
	h.Store.SaveBot(b)
	room := store.Room{ID: "room", Name: "Team", Members: []string{a.ID, b.ID}, LeadID: a.ID, ReplyMode: "lead"}
	h.SaveRoom(room)
	for range maxActivePerBot {
		h.Send(b, "private block")
		receive(t, starts)
	}
	h.SendRoom(room.ID, "@Bo queued", nil)
	h.mu.Lock()
	queued := len(h.queues[b.ID])
	h.mu.Unlock()
	if queued != 1 {
		t.Fatal("room task not queued")
	}
	room.Members = []string{a.ID}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	queued = len(h.queues[b.ID])
	h.mu.Unlock()
	if queued != 0 {
		t.Fatal("removed member still queued")
	}
	h.Stop(b.ID)
	eventually(t, func() bool { return !h.Busy(b.ID) })
	if len(starts) != 0 {
		t.Fatal("another member took over a canceled mention")
	}
	room.Members = append(room.Members, b.ID)
	h.SaveRoom(room)
	h.SendRoom(room.ID, "@Bo active", nil)
	receive(t, starts)
	room.Members = []string{a.ID}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return !h.Busy(b.ID) })
}

func TestRoomGrantScope(t *testing.T) {
	grants := make(chan mcp.Grant, 1)
	release := make(chan struct{})
	r := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		if strings.HasPrefix(in.Text, "Handoff ") {
			return nil
		}
		data, _ := os.ReadFile(in.MCP.Args[1])
		var g mcp.Grant
		json.Unmarshal(data, &g)
		grants <- g
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}, &driver.Echo{})
	a := r.bot("Ada", "test", "")
	b := r.bot("Bo", "echo", "")
	unmentioned := r.bot("Cy", "echo", "")
	outside := r.bot("Outside", "echo", "")
	room := store.Room{ID: "room", Name: "Team", Members: []string{a.ID, b.ID, unmentioned.ID}, LeadID: a.ID, ReplyMode: "lead"}
	r.h.SaveRoom(room)
	r.h.SendRoom(room.ID, "@Ada 问下 Cy", nil)
	g := receive(t, grants)
	client := &mcp.HTTPBackend{URL: g.URL, Token: g.Token}
	targets, err := client.ListRoomTargets(context.Background())
	if err != nil || !strings.Contains(targets, b.ID) || strings.Contains(targets, outside.ID) || !strings.Contains(targets, unmentioned.ID) {
		t.Fatalf("room targets %s %v", targets, err)
	}
	if _, err = client.AskBot(context.Background(), "Outside", "question"); err == nil {
		t.Fatal("room grant delegated outside room")
	}
	if _, err = client.AskBot(context.Background(), "Cy", "question"); err != nil {
		t.Fatal("could not delegate to an unmentioned teammate", err)
	}
	threads, err := client.ListThreads(context.Background())
	if err != nil || strings.Contains(threads, `"id":"`+a.ID+`"`) {
		t.Fatalf("room grant exposed private main %s %v", threads, err)
	}
	close(release)
	waitJobs(t, r.h)
}

func TestRoomMentionDelegatesByNameAndReturnsToolResult(t *testing.T) {
	const original = "@bqbot 问下aa，今天北京天气如何"
	const evidence = "天气测试记录为晴"
	r := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		backend, err := turnBackend(in)
		if err != nil {
			return err
		}
		switch {
		case in.Text == original:
			receipt, err := backend.AskBot(ctx, "aa", "查一下群里的天气记录")
			if err != nil {
				return err
			}
			retry, err := backend.AskBot(ctx, "teammate", "查一下群里的天气记录")
			if err != nil || retry != receipt {
				return fmt.Errorf("repeated handoff created another assignment: %v", err)
			}
			emit(driver.Event{Kind: driver.EvText, Text: receipt})
		case in.Model == "teammate":
			result, err := backend.CallExternal(ctx, "external_chat_history", json.RawMessage(`{"source":"team","message_id":"weather"}`))
			if err != nil || !strings.Contains(fmt.Sprint(result), evidence) {
				return fmt.Errorf("teammate could not read the group record: %v, %v", result, err)
			}
			emit(driver.Event{Kind: driver.EvText, Text: evidence})
		case strings.Contains(in.System, handoffResultInstruction):
			t.Error("original speaker was unnecessarily resumed")
		default:
			return errors.New("unexpected room participant or follow-up")
		}
		return nil
	}})
	for _, b := range []store.Bot{
		{ID: "lead", Name: "bqbot", Engine: "test", Model: "lead"},
		{ID: "teammate", Name: "aa", Engine: "test", Model: "teammate"},
		{ID: "outsider", Name: "aa", Engine: "test", Model: "outsider"},
	} {
		if err := r.st.SaveBot(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.h.SaveRoom(store.Room{ID: "team", Name: "Team", LeadID: "lead", Members: []string{"lead", "teammate"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.st.AppendRoom("team", store.Message{ID: "weather", Role: "user", Text: evidence}); err != nil {
		t.Fatal(err)
	}
	question, err := r.h.SendRoom("team", original, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitJobs(t, r.h)
	history, err := r.st.RoomTranscript("team")
	if err != nil || len(history) < 2 {
		t.Fatal("missing group conversation", err)
	}
	last := history[len(history)-1]
	if last.BotID != "teammate" || last.RequestID != question.ID || last.Text != evidence {
		t.Fatalf("result did not come back to the original sender: %+v", history)
	}
}

func TestStopRoomCancelsInFlightAutoRouting(t *testing.T) {
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))
	defer srv.Close()
	t.Setenv("BQBOT_TEST_DECISION_KEY", "local")
	h := testHarness(t, &driver.Echo{})
	b := store.Bot{ID: "ada", Name: "Ada", Engine: "echo"}
	h.Store.SaveBot(b)
	room := store.Room{ID: "room", Name: "Team", Members: []string{b.ID}, LeadID: b.ID, ReplyMode: "auto"}
	h.SaveRoom(room)
	h.Store.SaveDecisionSettings(store.DecisionSettings{BaseURL: srv.URL, APIKeyEnv: "BQBOT_TEST_DECISION_KEY", Model: "local"})
	result := make(chan error, 1)
	go func() { _, err := h.SendRoom(room.ID, "route", nil); result <- err }()
	receive(t, started)
	h.StopThread(room.ID)
	if err := receive(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped router: %v", err)
	}
	messages, _ := h.Store.RoomTranscript(room.ID)
	if len(messages) != 0 || h.Busy(b.ID) {
		t.Fatal("stopped router admitted work")
	}
}

func TestRoomHandoffUsesSharedContextAndRepliesOnce(t *testing.T) {
	inputs := make(chan driver.TurnInput, 1)
	r := newRig(t, &asker{}, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		if !strings.Contains(in.Text, "another of the person's bots, asks you this") {
			emit(driver.Event{Kind: driver.EvText, Text: roomPass})
			return nil
		}
		inputs <- in
		emit(driver.Event{Kind: driver.EvText, Text: "channel answer"})
		return nil
	}})
	a := r.bot("Ada", "asker", "")
	b := r.bot("Bo", "test", "")
	room := store.Room{ID: "room", Name: "Team", Instructions: "channel instruction", WorkDir: t.TempDir(), Members: []string{a.ID, b.ID}, LeadID: a.ID, ReplyMode: "lead"}
	r.h.SaveRoom(room)
	if _, err := r.h.SendRoom(room.ID, "ask Bo review", nil); err != nil {
		t.Fatal(err)
	}
	input := receive(t, inputs)
	waitJobs(t, r.h)
	if input.Dir != room.WorkDir || !strings.Contains(input.System, room.Instructions) || input.MCP == nil {
		t.Fatalf("handoff context %+v", input)
	}
	messages, err := r.st.RoomTranscript(room.ID)
	if err != nil || len(messages) != 4 || messages[len(messages)-1].BotID != b.ID || messages[len(messages)-1].Text != "channel answer" {
		t.Fatalf("room handoff %+v %v", messages, err)
	}
	var senders []string
	for _, m := range messages {
		if m.Role == "user" && m.From != "" {
			senders = append(senders, m.From+" "+m.BotID+" -> "+m.ToBotID)
		}
	}
	if strings.Join(senders, "|") != "Ada "+a.ID+" -> "+b.ID {
		t.Fatalf("wrong handoff authors or destinations: %v", senders)
	}
	main, _ := r.st.Transcript(a.ID)
	if len(main) != 0 {
		t.Fatal("room wake leaked into private conversation")
	}
}
