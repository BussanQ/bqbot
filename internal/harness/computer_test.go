package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

type computerTestEngine struct{}

func (*computerTestEngine) Name() string   { return "computer-test" }
func (*computerTestEngine) Binary() string { return "" }
func (*computerTestEngine) Run(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
	b, e := os.ReadFile(in.MCP.Args[1])
	if e != nil {
		return e
	}
	var grant mcp.Grant
	if e = json.Unmarshal(b, &grant); e != nil {
		return e
	}
	backend := &mcp.HTTPBackend{URL: grant.URL, Token: grant.Token}
	v, e := backend.CallExternal(ctx, "external_computer", json.RawMessage(`{"kind":"screenshot"}`))
	if e != nil {
		return e
	}
	b, _ = json.Marshal(v)
	emit(driver.Event{Kind: driver.EvText, Text: string(b)})
	return nil
}
func TestComputerPermissionAndConfigurationRevocation(t *testing.T) {
	ready, resume := make(chan struct{}), make(chan struct{})
	rig := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		close(ready)
		select {
		case <-resume:
		case <-ctx.Done():
			return ctx.Err()
		}
		return (&computerTestEngine{}).Run(ctx, in, emit)
	}})
	bot := rig.bot("Computer", "test", "")

	if err := rig.st.SaveBot(bot); err != nil {
		t.Fatal(err)
	}
	config := store.ComputerConfig{BotID: bot.ID, Provider: "vm", URL: "http://127.0.0.1:1/mcp", Enabled: true}
	if e := rig.st.SaveComputer(config); e != nil {
		t.Fatal(e)
	}
	if _, e := rig.h.Send(bot, "take a screenshot"); e != nil {
		t.Fatal(e)
	}
	receive(t, ready)
	config.Enabled = false
	if e := rig.st.SaveComputer(config); e != nil {
		t.Fatal(e)
	}
	close(resume)
	done := rig.wait(bot.ID)
	if done.Err == nil || !strings.Contains(done.Err.Error(), "configuration changed") {
		t.Fatal(done)
	}
}
func TestComputerScreenshotPersistsInTranscript(t *testing.T) {
	var frame bytes.Buffer
	if e := png.Encode(&frame, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]string{"protocolVersion": "2025-06-18"}
		if req.Method == "tools/call" {
			result = map[string]any{"content": []map[string]string{{
				"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString(frame.Bytes()),
			}}}
		}
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer server.Close()
	rig := newRig(t, &computerTestEngine{})
	bot := rig.bot("Computer", "computer-test", "")
	if e := rig.st.SaveComputer(store.ComputerConfig{BotID: bot.ID, Provider: "vm", URL: server.URL, Enabled: true}); e != nil {
		t.Fatal(e)
	}
	if _, e := rig.h.Send(bot, "screenshot"); e != nil {
		t.Fatal(e)
	}
	done := rig.wait(bot.ID)
	if done.Err != nil || done.Reply == nil || len(done.Reply.Attachments) != 1 {
		t.Fatal(done)
	}
	messages, e := rig.st.Transcript(bot.ID)
	if e != nil || len(messages) != 2 || len(messages[1].Attachments) != 1 || !strings.HasPrefix(messages[1].Attachments[0].Name, "computer-") {
		t.Fatal(messages, e)
	}
}

func TestConsultUsesTheSameConnectedToolsAsDirectChat(t *testing.T) {
	rig := newRig(t, &computerTestEngine{})
	bot := rig.bot("Computer", "computer-test", "")
	if e := rig.st.SaveComputer(store.ComputerConfig{BotID: bot.ID, Provider: "vm", URL: "http://127.0.0.1:1/mcp", Enabled: true}); e != nil {
		t.Fatal(e)
	}
	var catalogs [][]string
	for _, consult := range []bool{false, true} {
		job := &turn{ctx: context.Background(), bot: bot, consult: consult}
		in := &driver.TurnInput{MCP: &driver.MCPServer{}}
		cleanup, err := rig.h.prepareExternal(job, in)
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		catalogs = append(catalogs, in.MCP.Tools)
	}
	if !slices.Equal(catalogs[0], catalogs[1]) || !slices.Contains(catalogs[1], "external_computer") || !slices.Contains(catalogs[1], mcp.ToolReadWebpage) {
		t.Fatal(catalogs)
	}
}

func TestWorkspaceDoesNotBreakTextOnlyChat(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, &driver.OpenAI{})
	defer h.Close()
	b := store.Bot{ID: "text", Engine: "openai"}
	if err := st.SaveComputer(store.ComputerConfig{BotID: b.ID, Provider: "workspace", Enabled: true, URL: "http://127.0.0.1:1", TokenEnv: "VIEWER_TOKEN"}); err != nil {
		t.Fatal(err)
	}
	job := &turn{ctx: context.Background(), bot: b}
	in := driver.TurnInput{}
	closeTools, err := h.prepareExternal(job, &in)
	if closeTools != nil {
		defer closeTools()
	}
	if err != nil || in.MCP != nil || job.external != nil {
		t.Fatalf("text chat acquired a workspace tool: %v", err)
	}
}

func TestBuiltinLocalToolsRequireCurrentHost(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := New(st, &driver.Builtin{})
	defer h.Close()
	bot := store.Bot{ID: "local", Engine: "bqbot"}
	prepare := func(want bool) driver.TurnInput {
		t.Helper()
		job := &turn{ctx: t.Context(), bot: bot}
		in := driver.TurnInput{MCP: &driver.MCPServer{}}
		cleanup, err := h.prepareExternal(job, &in)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		if (in.CheckLocalTools != nil) != want {
			t.Fatalf("engine %s, expected local tools %v", bot.Engine, want)
		}
		for _, name := range []string{"bash", "read", "write", "edit", "glob", "grep"} {
			if slices.Contains(in.MCP.Tools, name) {
				t.Fatal("native tool leaked into MCP", name)
			}
		}
		return in
	}
	prepare(false)
	cfg := store.ComputerConfig{BotID: bot.ID, Provider: "host", Enabled: true, HostConsent: true}
	if err := st.SaveComputer(cfg); err != nil {
		t.Fatal(err)
	}
	active := prepare(true)
	if err := active.CheckLocalTools(); err != nil {
		t.Fatal(err)
	}
	bot.Engine = "pi"
	prepare(false)
	bot.Engine = "bqbot"
	cfg.Enabled = false
	if err := st.SaveComputer(cfg); err != nil {
		t.Fatal(err)
	}
	if active.CheckLocalTools() == nil {
		t.Fatal("disabled host still accessible")
	}
	prepare(false)
	for _, cfg := range []store.ComputerConfig{
		{BotID: bot.ID, Provider: "vm", Enabled: true, URL: "http://127.0.0.1:1"},
		{BotID: bot.ID, Provider: "workspace", Enabled: true, Managed: true},
	} {
		if err := st.SaveComputer(cfg); err != nil {
			t.Fatal(err)
		}
		prepare(false)
	}
}
