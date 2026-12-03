package harness

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

func TestConcurrentPrivateRequestsKeepTheirOwnRepliesAndApprovals(t *testing.T) {
	starts := make(chan driver.TurnInput, 4)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		starts <- in
		emit(driver.Event{Kind: driver.EvSession, Cursor: "cursor-" + in.Text})
		emit(driver.Event{Kind: driver.EvText, Text: "working " + in.Text})
		if in.Text == "recap" {
			return nil
		}
		decision, err := in.Approve(ctx, driver.ApprovalRequest{ID: "provider-1", Kind: "question", Question: in.Text})
		if err != nil {
			return err
		}
		emit(driver.Event{Kind: driver.EvText, Text: " answered " + decision.Answer})
		return nil
	}})
	b := savedBot(t, h)
	main, err := h.Store.Thread(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Store.SaveThreadCursor(main, "prior"); err != nil {
		t.Fatal(err)
	}
	send := func(text string) store.Message {
		t.Helper()
		m, err := h.Send(b, text)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	snap := func() Update {
		t.Helper()
		u, err := h.ConversationSnapshot(b.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	first := send("alpha")
	if in := receive(t, starts); in.Cursor != "prior" {
		t.Fatal("should resume sequential work")
	}
	eventually(t, func() bool { return len(snap().Approvals) == 1 })
	second := send("beta")
	if in := receive(t, starts); in.Cursor != "" {
		t.Fatal("two native processes shared a cursor")
	}
	eventually(t, func() bool { return len(snap().Approvals) == 2 })
	u := snap()
	if u.Running != 2 || len(u.LiveReplies) != 2 || len(u.Messages) != 4 {
		t.Fatalf("incomplete reconnect snapshot: %+v", u)
	}
	cards := map[string]string{}
	for _, card := range u.Approvals {
		cards[card.MessageID] = card.ID
	}
	if cards[first.ID] == "" || cards[second.ID] == "" || cards[first.ID] == cards[second.ID] {
		t.Fatal("approval collision", cards)
	}
	runs := map[string]string{}
	for _, m := range u.LiveReplies {
		if m.ReplyTo == nil || m.ReplyTo.ID != m.RequestID {
			t.Fatal("missing task origin", m)
		}
		runs[m.RequestID] = m.ID
	}
	if err := h.StopRun("different-chat", false, runs[first.ID]); err == nil {
		t.Fatal("accepted cross-chat stop")
	}
	if err := h.Approve(b.ID, cards[second.ID], driver.ApprovalDecision{Outcome: "answer", Answer: "blue"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return snap().Running == 1 })
	u = snap()
	if len(u.LiveReplies) != 1 || u.LiveReplies[0].RequestID != first.ID || len(u.Approvals) != 1 || u.Approvals[0].MessageID != first.ID {
		t.Fatal("completing beta cleared alpha")
	}
	if err := h.Approve(b.ID, cards[second.ID], driver.ApprovalDecision{Outcome: "answer", Answer: "stale"}); err == nil {
		t.Fatal("stale card answered a sibling task")
	}
	third := send("gamma")
	receive(t, starts)
	eventually(t, func() bool { return len(snap().Approvals) == 2 })
	for _, m := range snap().LiveReplies {
		if m.RequestID == third.ID {
			if err := h.StopRun(b.ID, false, m.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	eventually(t, func() bool { return snap().Running == 1 })
	if err := h.Approve(b.ID, cards[first.ID], driver.ApprovalDecision{Outcome: "answer", Answer: "gold"}); err != nil {
		t.Fatal(err)
	}
	waitJobs(t, h)
	rows, err := h.Store.Transcript(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{first.ID: "gold", second.ID: "blue", third.ID: "stopped"} {
		i := slices.IndexFunc(rows, func(m store.Message) bool { return m.RequestID == id && m.Role == "assistant" })
		if i < 0 || !strings.Contains(rows[i].Text, want) {
			t.Fatalf("lost result %s: %+v", want, rows)
		}
	}
	send("recap")
	in := receive(t, starts)
	waitJobs(t, h)
	if in.Cursor != "" || len(in.History) != 6 {
		t.Fatalf("next task did not replay all branches, cursor=%q history=%d", in.Cursor, len(in.History))
	}
}

func TestGroupDiscussionCanBeRecalledFromPrivateChat(t *testing.T) {
	inputs := make(chan driver.TurnInput, 2)
	release := make(chan struct{})
	r := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		inputs <- in
		if strings.HasPrefix(in.Text, "@ada") {
			emit(driver.Event{Kind: driver.EvText, Text: "讨论结论，发布时间为周五 16:30。"})
			return nil
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	ada := coordinationBot(t, r, "ada")
	bo := coordinationBot(t, r, "bo")
	ada.ApprovalMode = "full-auto"
	if err := r.h.SaveProfile(ada); err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "studio", Name: "发布群", Members: []string{ada.ID, bo.ID}, LeadID: ada.ID}
	if err := r.h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := r.h.SendRoom(room.ID, "@ada 确认发布时间", nil); err != nil {
		t.Fatal(err)
	}
	receive(t, inputs)
	waitJobs(t, r.h)
	if _, err := r.h.Send(ada, "发布群定的发布时间是几点？"); err != nil {
		t.Fatal(err)
	}
	in := receive(t, inputs)
	if !strings.Contains(in.System, "周五 16:30") || !strings.Contains(in.System, "发布群") {
		t.Fatal("group evidence missing from private turn")
	}
	backend, err := turnBackend(in)
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.CallExternal(t.Context(), "external_chat_history", json.RawMessage(`{"source":"studio","query":"讨论结论"}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), "周五 16:30") {
		t.Fatal("archive tool did not find original", string(raw))
	}
	close(release)
	waitJobs(t, r.h)
	rows, err := r.st.Transcript(ada.ID)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(rows, func(m store.Message) bool { return m.Text == "讨论结论，发布时间为周五 16:30。" }) {
		t.Fatal("group transcript was copied into visible private chat")
	}
}

func TestParallelCapacityCancelsOnlyWaitingAndActiveRequests(t *testing.T) {
	started := make(chan struct{}, maxActivePerBot+1)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, _ driver.TurnInput, _ func(driver.Event)) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}})
	b := savedBot(t, h)
	for range maxActivePerBot {
		if _, err := h.Send(b, "active"); err != nil {
			t.Fatal(err)
		}
		receive(t, started)
	}
	m, err := h.Send(b, "extra")
	if err != nil {
		t.Fatal(err)
	}
	u, err := h.ConversationSnapshot(b.ID, false)
	if err != nil || u.Queued != 1 || u.Running != maxActivePerBot {
		t.Fatal(u, err)
	}
	h.StopThread(b.ID)
	waitJobs(t, h)
	rows, err := h.Store.Transcript(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2*(maxActivePerBot+1) || !slices.ContainsFunc(rows, func(row store.Message) bool { return row.RequestID == m.ID && strings.Contains(row.Text, "stopped") }) {
		t.Fatal("admitted request lost after stop", len(rows))
	}
	select {
	case <-started:
		t.Fatal("canceled waiting task ran")
	default:
	}
}

func TestComputerAccessSharedAcrossConcurrentTurns(t *testing.T) {
	h := testHarness(t, &driver.Echo{})
	active := &turn{}
	sibling := &turn{}
	h.running["a"], h.running["b"] = active, sibling
	defer delete(h.running, "a")
	defer delete(h.running, "b")
	cfg := store.ComputerConfig{Provider: "workspace", URL: "https://example.test", BotID: "a"}
	h.bindComputer(active, cfg)
	cfg.BotID = "b"
	h.bindComputer(sibling, cfg)
	if !active.workspaceUse.takeover.TryLock() {
		t.Fatal("could not take over")
	}
	if release, err := sibling.workspaceUse.acquire(t.Context()); err == nil {
		release()
		t.Fatal("sibling entered during human takeover")
	}
	active.workspaceUse.takeover.Unlock()
	release, err := active.workspaceUse.acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if unlock, err := sibling.workspaceUse.acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		if unlock != nil {
			unlock()
		}
		t.Fatal("conflicting desktop actions", err)
	}
	release()
}

func TestDelegatedApprovalReturnsToOriginalPrivateChat(t *testing.T) {
	r := newRig(t, &asker{}, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		d, err := in.Approve(ctx, driver.ApprovalRequest{ID: "request", Kind: "tool", Tool: "write"})
		if err == nil {
			emit(driver.Event{Kind: driver.EvText, Text: d.Outcome})
		}
		return err
	}})
	ada := r.bot("Ada", "asker", "")
	bo := r.bot("Bo", "test", "")
	msg, err := r.h.Send(ada, "ask Bo draft the plan")
	if err != nil {
		t.Fatal(err)
	}
	var card *driver.ApprovalRequest
	for card == nil {
		u := receive(t, r.ups)
		if u.Approval != nil {
			if u.ApprovalChat != ada.ID || u.BotID != bo.ID {
				t.Fatal("approval went to a hidden chat")
			}
			card = u.Approval
		}
	}
	snapshot, err := r.h.FullSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(snapshot, func(u Update) bool { return u.ThreadID == ada.ID })
	if i < 0 || len(snapshot[i].Approvals) != 1 || snapshot[i].Approvals[0].MessageID != msg.ID || snapshot[i].Approvals[0].BotID != bo.ID {
		t.Fatal("could not restore the delegated approval after reconnect")
	}
	if err := r.h.Approve(bo.ID, card.ID, driver.ApprovalDecision{Outcome: "allow"}); err != nil {
		t.Fatal(err)
	}
	waitJobs(t, r.h)
	u, err := r.h.ConversationSnapshot(ada.ID, false)
	if err != nil || len(u.Approvals) != 0 {
		t.Fatal("resolved card persisted", err)
	}
}
