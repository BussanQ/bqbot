package harness

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

func TestRoomDirectedReplyKeepsOriginAndScope(t *testing.T) {
	calls := make(chan driver.TurnInput, 16)
	h := testHarness(t, &testDriver{run: func(_ context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		calls <- in
		if in.RoomReview {
			emit(driver.Event{Kind: driver.EvText, Text: roomPass})
		} else {
			emit(driver.Event{Kind: driver.EvText, Text: "draft for @Ada"})
		}
		return nil
	}})
	for _, id := range []string{"ada", "bo", "cy"} {
		if err := h.Store.SaveBot(store.Bot{ID: id, Name: id, Model: id, Engine: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	room := store.Room{ID: "studio", Name: "Studio", Members: []string{"ada", "bo", "cy"}, LeadID: "ada"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	send := func(text, replyID string, want ...string) (store.Message, driver.TurnInput) {
		t.Helper()
		user, err := h.SubmitRoom(room.ID, ChatInput{Text: text, ReplyTo: replyID})
		if err != nil {
			t.Fatal(err)
		}
		waitJobs(t, h)
		var models []string
		var first driver.TurnInput
		for len(calls) > 0 {
			in := <-calls
			if len(models) == 0 {
				first = in
			}
			models = append(models, in.Model)
		}
		if !slices.Equal(models, want) {
			t.Fatalf("recipients %v, want %v", models, want)
		}
		return user, first
	}
	send("@bo 发一版", "", "bo")
	history, err := h.Store.RoomTranscript(room.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("original: %+v, %v", history, err)
	}
	original := history[1]
	bo, err := h.Bot("bo")
	if err != nil {
		t.Fatal(err)
	}
	bo.Name = "Editor"
	if err := h.SaveProfile(bo); err != nil {
		t.Fatal(err)
	}
	user, in := send("这段再展开", original.ID, "bo")
	if user.Text != "这段再展开" || user.ReplyTo == nil || user.ReplyTo.Author != "bo" || user.ReplyTo.BotID != "bo" || !strings.Contains(in.Text, original.Text) {
		t.Fatalf("quoted reply %+v, model input %q", user, in.Text)
	}
	send("@ada 核对", original.ID, "ada")
	send("@everyone 看一下", original.ID, room.Members...)
	room.Members = []string{"ada", "cy"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SubmitRoom(room.ID, ChatInput{Text: "继续", ReplyTo: original.ID}); !errors.Is(err, ErrRoomAddress) {
		t.Fatalf("removed recipient: %v", err)
	}
	if _, err := h.SubmitThread("cy", ChatInput{Text: "跨会话", ReplyTo: original.ID}); !errors.Is(err, ErrReplyTarget) {
		t.Fatalf("foreign quote: %v", err)
	}
	rows, err := h.Store.RoomTranscript(room.ID)
	if err != nil || len(rows) != 8 || rows[2].ReplyTo == nil || rows[2].ReplyTo.ID != original.ID {
		t.Fatalf("durable quote or rejected submissions: %+v %v", rows, err)
	}
	legacy := store.Message{ID: "legacy", Role: "user", From: "Old bot", Text: "handoff before author IDs"}
	if err := h.Store.AppendRoom(room.ID, legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SubmitRoom(room.ID, ChatInput{Text: "继续", ReplyTo: legacy.ID}); !errors.Is(err, ErrRoomAddress) {
		t.Fatalf("unidentified previous sender: %v", err)
	}
	send("@cy 接一下", legacy.ID, "cy")
}

func TestReplyToStreamingMessageDuringSteering(t *testing.T) {
	ready := make(chan struct{})
	steered := make(chan string, 1)
	h := testHarness(t, &testDriver{steer: true, run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		emit(driver.Event{Kind: driver.EvText, Text: "first draft"})
		close(ready)
		select {
		case text := <-in.Steer:
			steered <- text
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	b := savedBot(t, h)
	if _, err := h.Send(b, "start"); err != nil {
		t.Fatal(err)
	}
	receive(t, ready)
	snaps, err := h.FullSnapshot()
	if err != nil || len(snaps) != 1 || snaps[0].Reply == nil {
		t.Fatalf("live snapshot: %+v, %v", snaps, err)
	}
	id := snaps[0].Reply.ID
	msg, err := h.SubmitThread(b.ID, ChatInput{Text: "expand", Mode: "steer", ReplyTo: id})
	if err != nil {
		t.Fatal(err)
	}
	if msg.ReplyTo == nil || msg.ReplyTo.Text != "first draft" || msg.ReplyTo.Author != b.Name || !strings.Contains(receive(t, steered), "first draft") {
		t.Fatalf("steering lost quote: %+v", msg)
	}
}

func TestRoomMentionAddressing(t *testing.T) {
	bots := []store.Bot{{ID: "a", Name: "Bo"}, {ID: "b", Name: "Bo Li"}, {ID: "c", Name: "审阅"}, {ID: "everyone", Name: "Everyone"}}
	room := store.Room{Members: []string{"a", "b", "c", "everyone"}}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"@Bo Li 和 ＠审阅请核对 @Bo Li", []string{"b", "c"}},
		{"@c@a", []string{"c", "a"}},
		{"@{everyone}", []string{"everyone"}},
		{"通知＠所有人", room.Members},
		{"me@bo.example @body", nil},
		{"@ 这个符号怎么用", nil},
	} {
		ids, err := roomMentions(room, bots, tc.text)
		if err != nil || !slices.Equal(ids, tc.want) {
			t.Errorf("%q = %v, %v", tc.text, ids, err)
		}
	}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"＠审阅 请核对 @Bo 的回答", []string{"c"}},
		{"@Bo Li 需要补充吗？", []string{"b"}},
		{"@everyone 看看", nil},
		{"@ 是符号，例如 @Bo", nil},
	} {
		ids, err := parseRoomMentions(room, bots, tc.text, true)
		if err != nil || !slices.Equal(ids, tc.want) {
			t.Errorf("peer reply %q = %v, %v", tc.text, ids, err)
		}
	}
	bots[2].Name = "BO"
	if _, err := roomMentions(room, bots, "@Bo 帮忙"); !errors.Is(err, ErrRoomAddress) {
		t.Fatalf("ambiguous mention: %v", err)
	}
	if _, err := roomMentions(room, bots, " @missing 核对"); !errors.Is(err, ErrRoomAddress) {
		t.Fatalf("unknown addressee: %v", err)
	}
}
