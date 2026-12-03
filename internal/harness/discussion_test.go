package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

func TestRoomRepeatedAnswersAreSuppressedPerRequest(t *testing.T) {
	h := testHarness(t, &testDriver{run: func(_ context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		for _, part := range []string{"周五", "发布"} {
			emit(driver.Event{Kind: driver.EvText, Text: part})
		}
		if in.Model == "c" {
			emit(driver.Event{Kind: driver.EvText, Text: "，时间为 16 点。"})
		}
		return nil
	}})
	for _, id := range []string{"a", "b", "c"} {
		if err := h.Store.SaveBot(store.Bot{ID: id, Name: id, Model: id, Engine: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.SaveRoom(store.Room{ID: "team", Name: "Team", Members: []string{"a", "b", "c"}, LeadID: "a"}); err != nil {
		t.Fatal(err)
	}
	events, stop := h.Subscribe()
	defer stop()
	for range 2 {
		m, err := h.SendRoom("team", "哪天发布？", nil)
		if err != nil {
			t.Fatal(err)
		}
		waitJobs(t, h)
		rows, err := h.Store.RoomTranscript("team")
		if err != nil {
			t.Fatal(err)
		}
		var answers []string
		for _, row := range rows {
			if row.RequestID == m.ID && row.Role == "assistant" {
				answers = append(answers, row.Text)
			}
		}
		if !slices.Equal(answers, []string{"周五发布", "周五发布，时间为 16 点。"}) {
			t.Fatal(answers)
		}
		for {
			u := receive(t, events)
			if u.BotID == "b" && (u.Reply != nil || u.Event != nil && u.Event.Kind == driver.EvText) {
				t.Fatalf("duplicate streamed: %+v", u)
			}
			if u.Done && u.BotID == "c" {
				break
			}
		}
	}
}

func TestRoomDiscussionPeerRepliesAndSilentPass(t *testing.T) {
	// Exercise the same streamed chat-completions path used by configured API bots.
	type message struct{ Role, Content string }
	type request struct {
		Model    string
		Messages []message
	}
	requests := make(chan request, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "bad request", 400)
			return
		}
		requests <- req
		chunks := []string{" [[", "PASS", "]] "}
		has := func(content string) bool {
			return slices.Contains(req.Messages, message{"user", content})
		}
		switch {
		case req.Model == "bo" && !has("Ada: Friday works."):
			chunks = []string{"Ada, does Friday work?"}
		case req.Model == "ada" && has("Bo: Ada, does Friday work?"):
			chunks = []string{"Friday works."}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, chunk := range chunks {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", chunk)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	t.Setenv("OPENAI_API_KEY", "")
	h := testHarness(t, &driver.OpenAI{})
	if err := h.Store.SaveSettings(map[string]driver.EngineSettings{"openai": {BaseURL: server.URL}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Ada", "Bo", "Cy"} {
		id := strings.ToLower(name)
		if err := h.Store.SaveBot(store.Bot{ID: id, Name: name, Engine: "openai", Model: id}); err != nil {
			t.Fatal(err)
		}
	}
	room := store.Room{ID: "room", Name: "Team", Members: []string{"cy", "bo", "ada"}, LeadID: "bo", ReplyMode: "lead"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := h.Subscribe()
	defer unsubscribe()
	if _, err := h.SendRoom(room.ID, "plan the release", nil); err != nil {
		t.Fatal(err)
	}
	waitJobs(t, h)
	transcript, err := h.Store.RoomTranscript(room.ID)
	if err != nil || len(transcript) != 3 || transcript[1].From != "Bo" || transcript[2].From != "Ada" {
		t.Fatalf("shared transcript %+v, %v", transcript, err)
	}
	// Bo spoke, Cy passed and Ada answered. Nobody is asked to restate it.
	if got := len(requests); got != 3 {
		t.Fatalf("got %d model calls", got)
	}
	for i, id := range []string{"bo", "cy", "ada"} {
		req := <-requests
		if req.Model != id || !strings.Contains(req.Messages[0].Content, roomPass) {
			t.Fatalf("model request %d: %+v", i, req)
		}
	}
	users, finished := 0, 0
	for finished < 3 {
		u := receive(t, events)
		if u.User != nil {
			users++
		}
		if u.Done {
			finished++
		}
		if u.Reply != nil && (u.Reply.Text == "" || strings.Contains(u.Reply.Text, "[[")) || u.Event != nil && strings.Contains(u.Event.Text, "[[") {
			t.Fatalf("silent decision leaked: %+v", u)
		}
	}
	if users != 1 {
		t.Fatalf("%d shared user events", users)
	}
}

func TestRoomParallelRequestsIsolateTheirPeerReviews(t *testing.T) {
	type call struct {
		in     driver.TurnInput
		output chan string
	}
	inputs := make(chan call, 8)
	h := testHarness(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		output := make(chan string, 1)
		inputs <- call{in, output}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case reply := <-output:
			emit(driver.Event{Kind: driver.EvText, Text: reply})
			return nil
		}
	}})
	for _, id := range []string{"ada", "bo"} {
		if err := h.Store.SaveBot(store.Bot{ID: id, Name: id, Engine: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	room := store.Room{ID: "studio", Name: "Studio", LeadID: "ada", Members: []string{"ada", "bo"}}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendRoom(room.ID, "first", nil); err != nil {
		t.Fatal(err)
	}
	first := receive(t, inputs)
	if _, err := h.SendRoom(room.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	second := receive(t, inputs)
	if second.in.Text != "second" {
		t.Fatal(second.in.Text)
	}
	second.output <- "Saturday"
	peer2 := receive(t, inputs)
	first.output <- "Friday"
	peer1 := receive(t, inputs)
	for _, pair := range []struct {
		in         driver.TurnInput
		own, other string
	}{{peer1.in, "Friday", "Saturday"}, {peer2.in, "Saturday", "Friday"}} {
		if !pair.in.RoomReview {
			t.Fatal("peer did not review the triggering round")
		}
		var seen bool
		for _, m := range pair.in.History {
			if strings.Contains(m.Text, pair.other) {
				t.Fatal("unrelated concurrent reply in peer history")
			}
			if strings.Contains(m.Text, pair.own) {
				seen = true
			}
		}
		if !seen {
			t.Fatal("missing peer reply")
		}
	}
	h.StopThread(room.ID)
	waitJobs(t, h)
	if len(inputs) != 0 {
		t.Fatal("a waiting member ran after stop")
	}
	snapshots, err := h.FullSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range snapshots {
		if u.RoomID == room.ID && (u.Busy || u.Queued != 0 || u.Reply != nil) {
			t.Fatalf("room still active after stop: %+v", u)
		}
	}
}

func TestRoomPeerQuestionsReachPreviousSpeakers(t *testing.T) {
	var speakers []string
	answers := []string{"@Bo 有几件？", "@Ada 有三件，需要保留一件吗？", "@Bo 请核实可用量。", "@Ada 可用两件。", "结论是两件。"}
	h := testHarness(t, &testDriver{run: func(_ context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		if len(speakers) >= len(answers) {
			t.Errorf("unexpected follow-up from %s", in.Model)
			return nil
		}
		emit(driver.Event{Kind: driver.EvText, Text: answers[len(speakers)]})
		speakers = append(speakers, in.Model)
		return nil
	}})
	for _, id := range []string{"ada", "bo", "cy"} {
		if err := h.Store.SaveBot(store.Bot{ID: id, Name: id, Model: id, Engine: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	room := store.Room{ID: "team", Name: "Team", Members: []string{"ada", "bo", "cy"}, LeadID: "ada"}
	if err := h.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SendRoom(room.ID, "@ada 请找 bo 核实库存", nil); err != nil {
		t.Fatal(err)
	}
	waitJobs(t, h)
	if !slices.Equal(speakers, []string{"ada", "bo", "ada", "bo", "ada"}) {
		t.Fatalf("speakers %v", speakers)
	}
	history, err := h.Store.RoomTranscript(room.ID)
	if err != nil || len(history) != 1+len(answers) {
		t.Fatalf("shared transcript: %v, %v", history, err)
	}
	for i := 2; i < len(history); i++ {
		m := history[i]
		if m.ReplyTo == nil || m.ReplyTo.ID != history[i-1].ID || m.ReplyTo.BotID != history[i-1].BotID {
			t.Fatalf("lost peer question in reply %d: %+v", i, m)
		}
	}
}
