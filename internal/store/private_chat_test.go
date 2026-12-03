package store

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"bqbot/internal/driver"
)

func TestMergeOldPrivateChatsOnce(t *testing.T) {
	s, a, b := phase3Store(t)
	start := time.Now()
	mustStore(t, s.Append(a.ID, Message{ID: "main", Role: "user", Text: "middle", At: start}))
	attachment := driver.Attachment{Name: "plan.md", MIME: driver.FileMIME, Data: "aGk="}
	for _, id := range []string{"old-open", "old-closed"} {
		mustStore(t, s.SaveThread(Thread{ID: id, BotID: a.ID, Title: id}))
	}
	mustStore(t, s.AppendThread("old-open", Message{ID: "early", Role: "user", Text: "deadline", At: start.Add(-time.Hour), Attachments: []driver.Attachment{attachment}}))
	mustStore(t, s.AppendThread("old-closed", Message{ID: "final", Role: "assistant", Text: "deadline Friday", At: start.Add(time.Hour), ReplyTo: &MessageReference{ID: "early", Text: "deadline"}}))
	mustStore(t, s.CloseThread("old-closed"))
	mustStore(t, s.SaveMemory(a.ID, Memory{ID: "note", Text: "original note"}))
	mustStore(t, s.SaveMemory("old-open", Memory{ID: "note", Text: "launch Friday"}))
	mustStore(t, s.AppendHandoff(b.ID, a.ID, Message{ID: "handoff", Role: "assistant", Text: "separate execution"}))
	mustStore(t, s.SaveThread(Thread{ID: "cli", BotID: a.ID, Title: "CLI task", Kind: "task"}))
	mustStore(t, s.AppendThread("cli", Message{ID: "internal", Role: "user", Text: "internal execution"}))
	// Simulate a restart after the transcript was replaced but before index commit.
	before, err := s.Threads("")
	mustStore(t, err)
	mustStore(t, s.MergePrivateChats())
	mustStore(t, writeJSON(s.threadIndexPath(), before))
	s, err = Open(s.dir)
	mustStore(t, err)
	mustStore(t, s.MergePrivateChats())
	mustStore(t, s.MergePrivateChats())
	rows, err := s.Transcript(a.ID)
	mustStore(t, err)
	if len(rows) != 3 || rows[0].ID != "early" || rows[1].ID != "main" || rows[2].ID != "final" || rows[2].ReplyTo.ID != "early" || !slices.Equal(rows[0].Attachments, []driver.Attachment{attachment}) {
		t.Fatalf("lost, duplicated or reordered messages: %+v", rows)
	}
	for _, m := range rows {
		if m.ThreadID != a.ID {
			t.Fatal("inaccessible search target", m.ThreadID)
		}
	}
	notes, err := s.Memories(a.ID)
	mustStore(t, err)
	if len(notes) != 2 || notes[0].ID == notes[1].ID || !slices.ContainsFunc(notes, func(n Memory) bool { return n.Text == "launch Friday" }) {
		t.Fatal(notes)
	}
	main, err := s.Thread(a.ID)
	mustStore(t, err)
	if main.Cursor != "" || main.Closed {
		t.Fatal("stale main chat", main)
	}
	for _, id := range []string{"old-open", "old-closed"} {
		meta, err := s.Thread(id)
		mustStore(t, err)
		if !meta.Closed || meta.Kind != "merged" {
			t.Fatal(meta)
		}
		if _, err = os.Stat(s.conversationPath(meta)); err != nil {
			t.Fatal("missing original", err)
		}
	}
	hits, err := s.Search("deadline")
	mustStore(t, err)
	if len(hits) != 2 || hits[0].ThreadID != a.ID || hits[1].ThreadID != a.ID {
		t.Fatal(hits)
	}
}

func TestChatRecallReadsOnlyWitnessedHistory(t *testing.T) {
	s, a, b := phase3Store(t)
	c := Bot{ID: "cy", Name: "Cy", Engine: "echo"}
	mustStore(t, s.SaveBot(c))
	room := Room{ID: "planning", Name: "规划组", Members: []string{a.ID, b.ID}, LeadID: a.ID}
	mustStore(t, s.SaveRoom(room))
	long := strings.Repeat("原", 4500) + "发布预算是 8320 元"
	mustStore(t, s.AppendRoom(room.ID, Message{ID: "old", Role: "assistant", From: "Beta", BotID: b.ID, Text: long, At: time.Now()}))
	// Ada leaves, and a new member joins.
	room.Members = []string{b.ID, c.ID}
	room.LeadID = b.ID
	mustStore(t, s.SaveRoom(room))
	mustStore(t, s.AppendRoom(room.ID, Message{ID: "new", Role: "user", Text: "发布预算变更", At: time.Now()}))
	mustStore(t, s.SaveRoom(Room{ID: "another", Name: "新群", Members: []string{a.ID, c.ID}, LeadID: a.ID}))
	mustStore(t, s.Append(b.ID, Message{ID: "private", Role: "user", Text: "发布预算私信", At: time.Now()}))
	s, err := Open(s.dir)
	mustStore(t, err)
	read := func(bot, room string, q ChatQuery, auto bool) []ChatExcerpt {
		t.Helper()
		rows, err := s.RecallChats(bot, room, q, auto, "")
		mustStore(t, err)
		return rows
	}
	q := ChatQuery{Query: "规划组的发布预算是多少"}
	hits := read(a.ID, "", q, true)
	if len(hits) != 1 || hits[0].ID != "old" || hits[0].Author != "Beta" || !strings.Contains(hits[0].Text, "8320") {
		t.Fatal("old group evidence not accessible to former participant", hits)
	}
	q = ChatQuery{Source: "planning", MessageID: "old"}
	first := read(a.ID, "", q, false)
	if len(first) != 1 || first[0].Next != 4000 {
		t.Fatal("missing original message page")
	}
	q.Start = first[0].Next
	second := read(a.ID, "", q, false)
	if len(second) != 1 || first[0].Text+second[0].Text != long || second[0].Next != 0 {
		t.Fatal("original lost during pagination")
	}
	for _, scope := range []struct {
		bot, room string
		q         ChatQuery
	}{{a.ID, "", ChatQuery{MessageID: "new"}}, {c.ID, "", ChatQuery{MessageID: "old"}}, {a.ID, "another", q}, {a.ID, "", ChatQuery{MessageID: "private"}}} {
		if got := read(scope.bot, scope.room, scope.q, false); len(got) != 0 {
			t.Fatal("record crossed membership boundary", scope, got)
		}
	}
	mustStore(t, s.AppendRoom(room.ID, Message{ID: "appended", Role: "user", Text: "another budget", At: time.Now()}))
	if got := read(b.ID, "", ChatQuery{MessageID: "appended"}, false); len(got) != 1 {
		t.Fatal("index missed appended messages")
	}
}
