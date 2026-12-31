package harness

import (
	"context"
	"slices"
	"testing"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

type phaseDriver struct {
	step chan string
	done chan struct{}
}

func (d *phaseDriver) Name() string   { return "phase" }
func (d *phaseDriver) Binary() string { return "" }
func (d *phaseDriver) Run(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
	defer func() {
		select {
		case <-d.done:
		default:
			close(d.done)
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case cmd, ok := <-d.step:
			if !ok {
				return nil
			}
			switch cmd {
			case "thinking":
				emit(driver.Event{Kind: driver.EvThinking})
				emit(driver.Event{Kind: driver.EvThinking}) // duplicate must not emit twice
			case "tool_start":
				emit(driver.Event{Kind: driver.EvTool, ToolID: "t1", Text: "bash: ls"})
			case "tool_done":
				emit(driver.Event{Kind: driver.EvToolResult, ToolID: "t1", Text: "bash: ls", Status: driver.ToolCompleted, Output: "ok"})
			case "ask":
				if _, err := in.RequestInput(ctx, driver.InputRequest{Kind: "question", Question: "继续吗？"}); err != nil {
					return err
				}
			case "text":
				emit(driver.Event{Kind: driver.EvText, Text: "完成"})
			}
		}
	}
}

func TestHarnessTurnPhasesAndActiveSince(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	drv := &phaseDriver{step: make(chan string), done: make(chan struct{})}
	h := New(st, drv)
	defer h.Close()

	bot := store.Bot{ID: "bot1", Name: "Bot", Engine: "phase"}
	if err := st.SaveBot(bot); err != nil {
		t.Fatal(err)
	}
	updates, unsub := h.Subscribe()
	defer unsub()

	if _, err := h.Send(bot, "查状态"); err != nil {
		t.Fatal(err)
	}

	waitPhase := func(want string) Update {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case u := <-updates:
				if u.ThreadID == bot.ID && u.Phase == want {
					return u
				}
			case <-deadline:
				t.Fatalf("timed out waiting for phase %q", want)
			}
		}
	}

	uWork := waitPhase(PhaseWorking)
	if uWork.ActiveSince.IsZero() {
		t.Fatal("expected non-zero ActiveSince while working")
	}

	drv.step <- "thinking"
	uThink := waitPhase(PhaseThinking)
	if !uThink.ActiveSince.Equal(uWork.ActiveSince) {
		t.Fatalf("ActiveSince changed across turn: %v -> %v", uWork.ActiveSince, uThink.ActiveSince)
	}

	drv.step <- "tool_start"
	waitPhase(PhaseTool)
	snap, err := h.ConversationSnapshot(bot.ID, false)
	if err != nil || snap.Phase != PhaseTool || !snap.ActiveSince.Equal(uWork.ActiveSince) {
		t.Fatalf("unexpected tool snapshot: %+v err=%v", snap, err)
	}

	drv.step <- "tool_done"
	waitPhase(PhaseThinking)

	go func() { drv.step <- "ask" }()
	uWait := waitPhase(PhaseWaiting)
	if uWait.Approval == nil {
		t.Fatal("expected approval request on waiting update")
	}
	if err := h.AnswerInput(bot.ID, uWait.Approval.ID, driver.InputReply{Outcome: "answer", Answer: "继续"}); err != nil {
		t.Fatal(err)
	}
	waitPhase(PhaseThinking)

	drv.step <- "text"
	waitPhase(PhaseResponding)

	close(drv.step)
	<-drv.done
	uDone := waitPhase("")
	if uDone.Busy || !uDone.ActiveSince.IsZero() {
		t.Fatalf("expected idle cleared status after completion, got %+v", uDone)
	}

	// Verify room snapshot exposes sorted ActiveMembers alongside Phase, and
	// sending another room message while busy preserves live status and timer.
	room := store.Room{ID: "r1", Name: "Room", Members: []string{bot.ID}, LeadID: bot.ID}
	if err := st.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	drv.step = make(chan string)
	drv.done = make(chan struct{})
	if _, err := h.SendRoom(room.ID, "大家好", nil); err != nil {
		t.Fatal(err)
	}
	drv.step <- "tool_start"
	var toolSince time.Time
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rs, err := h.ConversationSnapshot(room.ID, true)
		if err == nil && rs.Phase == PhaseTool && slices.Equal(rs.ActiveMembers, []string{bot.ID}) && !rs.ActiveSince.IsZero() {
			toolSince = rs.ActiveSince
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if toolSince.IsZero() {
		close(drv.step)
		<-drv.done
		t.Fatal("room snapshot did not expose Phase, ActiveMembers, and ActiveSince")
	}

	// Drain earlier updates, then send a queued follow-up message while bot1 is still running a tool.
	for {
		select {
		case <-updates:
		default:
			goto drained
		}
	}
drained:
	second, err := h.SubmitRoom(room.ID, ChatInput{Text: "追问一下", Mode: "queue"})
	if err != nil {
		close(drv.step)
		<-drv.done
		t.Fatal(err)
	}
	sawShared := false
	timeout := time.After(3 * time.Second)
	for !sawShared {
		select {
		case u := <-updates:
			if u.RoomID == room.ID && u.User != nil && u.User.ID == second.ID {
				sawShared = true
				if !u.Busy || u.Running != 1 || u.Phase != PhaseTool || !u.ActiveSince.Equal(toolSince) || !slices.Equal(u.ActiveMembers, []string{bot.ID}) {
					h.Stop(bot.ID)
					<-drv.done
					t.Fatalf("busy room shared user broadcast lost active state: %+v (want since=%v)", u, toolSince)
				}
			}
		case <-timeout:
			h.Stop(bot.ID)
			<-drv.done
			t.Fatal("timed out waiting for shared room user update")
		}
	}
	// Stop bot cleanly so the queued second turn does not block test cleanup.
	h.Stop(bot.ID)
	<-drv.done
}
