package driver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestACPHelper is a real interactive subprocess. It waits for each request and
// validates client responses before producing the next protocol message.
func TestACPHelper(t *testing.T) {
	mode := os.Getenv("BQBOT_ACP_HELPER")
	if mode == "" {
		return
	}
	fail := func(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(2) }
	input := bufio.NewScanner(os.Stdin)
	readMessage := func() map[string]any {
		if !input.Scan() {
			fail("client closed stdin")
		}
		var m map[string]any
		if err := json.Unmarshal(input.Bytes(), &m); err != nil {
			fail("bad client JSON")
		}
		return m
	}
	write := func(m any) {
		if err := json.NewEncoder(os.Stdout).Encode(m); err != nil {
			os.Exit(2)
		}
	}
	reply := func(m map[string]any, result any) {
		write(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": result})
	}
	m := readMessage()
	if m["method"] != "initialize" {
		fail("expected initialize")
	}
	reply(m, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]bool{"loadSession": mode != "no-load"}})
	m = readMessage()
	if mode == "expired" || mode == "generic" {
		if m["method"] != "session/load" {
			fail("expected load")
		}
		message := "authorization failed"
		if mode == "expired" {
			message = "Session not found"
		}
		write(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": -32000, "message": message}})
		os.Exit(0)
	}
	if mode == "resume" {
		if m["method"] != "session/load" {
			fail("expected load")
		}
		write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "old replay"}}}})
	} else if m["method"] != "session/new" {
		fail("expected new")
	}
	reply(m, map[string]any{"sessionId": "grok-s", "configOptions": []any{map[string]any{"id": "effort", "options": []any{map[string]string{"value": "high"}}}}})
	m = readMessage()
	if m["method"] != "session/set_model" || m["params"].(map[string]any)["modelId"] != "chosen" {
		fail("expected chosen model")
	}
	reply(m, map[string]any{})
	m = readMessage()
	if m["method"] != "session/set_config_option" {
		fail("expected effort")
	}
	reply(m, map[string]any{})
	m = readMessage()
	if m["method"] != "session/prompt" {
		fail("expected prompt")
	}
	prompt, _ := json.Marshal(m["params"])
	if mode == "resume" && !strings.Contains(string(prompt), "current bot instructions") {
		fail("resumed session missed current instructions")
	}
	if !strings.Contains(string(prompt), "image/png") {
		fail("missing image")
	}
	if mode == "cancel" {
		write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "cancel now"}}}})
		readMessage()
		os.Exit(2)
	}
	write(map[string]any{"jsonrpc": "2.0", "id": "unknown", "method": "dangerous/newApproval", "params": map[string]any{}})
	if got := readMessage(); got["error"] == nil || got["result"] != nil {
		fail("unknown request was not denied")
	}
	write(map[string]any{"jsonrpc": "2.0", "id": "permission", "method": "session/request_permission", "params": map[string]any{
		"toolCall": map[string]any{"toolCallId": "tool1", "title": "Write", "kind": "edit", "rawInput": map[string]string{"path": "x"}},
		"options":  []any{map[string]string{"optionId": "yes", "kind": "allow_once"}, map[string]string{"optionId": "no", "kind": "reject_once"}},
	}})
	got := readMessage()
	outcome := got["result"].(map[string]any)["outcome"].(map[string]any)
	want := "no"
	if outcome["optionId"] != want {
		fail("unexpected approval decision")
	}
	write(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hello"}}}})
	reply(m, map[string]string{"stopReason": "end_turn"})
	os.Exit(0)
}

func acpTestInput(t *testing.T, mode string) TurnInput {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper")
	}
	t.Setenv("BQBOT_ACP_HELPER", mode)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "grok-test")
	script := "#!/bin/sh\nexec '" + strings.ReplaceAll(exe, "'", "'\\''") + "' -test.run=^TestACPHelper$ -- \"$@\"\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return TurnInput{Text: "hello", Model: "chosen", Effort: "high", Dir: dir, Settings: EngineSettings{Path: bin}, Attachments: []Attachment{{MIME: "image/png", Data: "aGk="}}}
}

func TestGrokInteractive(t *testing.T) {
	for _, mode := range []string{"allow", "deny", "no-callback", "resume", "callback-error"} {
		t.Run(mode, func(t *testing.T) {
			in := acpTestInput(t, mode)
			calls := 0
			if mode == "resume" {
				in.Cursor = "previous"
				in.System = "current bot instructions"
			}
			if mode != "no-callback" {
				in.RequestInput = func(ctx context.Context, request InputRequest) (InputReply, error) {
					calls++
					t.Errorf("unexpected question: %+v", request)
					return InputReply{}, fmt.Errorf("unexpected question")
				}
			}
			events, err := collect(t, &Grok{Bin: "must-use-custom-path"}, in)
			if err != nil || text(events) != "hello" {
				t.Fatalf("events %v error %v", events, err)
			}
			if calls != 0 {
				t.Fatalf("callback count %d", calls)
			}
		})
	}
}

func TestGrokToolUpdates(t *testing.T) {
	var events []Event
	c := &acpConnection{stream: true, sessionID: "s", emit: func(e Event) { events = append(events, e) }}
	for _, params := range []string{
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"call","title":"Read"}}`,
		`{"sessionId":"other","update":{"sessionUpdate":"tool_call_update","toolCallId":"call","rawOutput":"wrong session"}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"call","status":"in_progress","content":[{"type":"content","content":{"type":"text","text":"line one\nline two"}}]}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"call","status":"failed","rawOutput":"read error"}}`,
	} {
		if err := c.incoming(acpMessage{Method: "session/update", Params: json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(events) != 3 || events[0].Text != "Read" || events[1].Output != "line one\nline two" ||
		events[2] != (Event{Kind: EvToolResult, ToolID: "call", Status: ToolFailed, Output: "read error"}) {
		t.Fatalf("tool events: %+v", events)
	}
}

func TestGrokSessionExpiration(t *testing.T) {
	for _, mode := range []string{"expired", "generic", "no-load"} {
		t.Run(mode, func(t *testing.T) {
			in := acpTestInput(t, mode)
			in.Cursor = "previous"
			_, err := collect(t, &Grok{}, in)
			if err == nil || errors.Is(err, ErrSessionExpired) != (mode == "expired") {
				t.Fatalf("error %v", err)
			}
		})
	}
}

func TestGrokCancel(t *testing.T) {
	in := acpTestInput(t, "cancel")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := (&Grok{}).Run(ctx, in, func(e Event) {
		if e.Kind == EvText {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v", err)
	}
}
