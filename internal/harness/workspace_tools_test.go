package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/store"
)

func workspaceBackend(in driver.TurnInput) (*mcp.HTTPBackend, error) {
	if in.MCP == nil {
		return nil, errors.New("missing turn tools")
	}
	data, err := os.ReadFile(in.MCP.Args[len(in.MCP.Args)-1])
	if err != nil {
		return nil, err
	}
	var grant mcp.Grant
	if err = json.Unmarshal(data, &grant); err != nil {
		return nil, err
	}
	return &mcp.HTTPBackend{URL: grant.URL, Token: grant.Token}, nil
}

func TestWorkspaceTakeoverFlow(t *testing.T) {
	for _, outcome := range []string{"done", "deny", "cancel", "reconfigured"} {
		t.Run(outcome, func(t *testing.T) {
			var mu sync.Mutex
			var observed []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" {
					w.WriteHeader(401)
					return
				}
				var req struct {
					ID     json.RawMessage
					Method string
					Params struct{ Arguments struct{ Kind, Target string } }
				}
				json.NewDecoder(r.Body).Decode(&req)
				if len(req.ID) == 0 {
					w.WriteHeader(202)
					return
				}
				var result any = map[string]string{"protocolVersion": "2025-06-18"}
				if req.Method == "tools/call" {
					mu.Lock()
					observed = append(observed, req.Params.Arguments.Kind+"/"+req.Params.Arguments.Target)
					mu.Unlock()
					result = map[string]any{"content": []map[string]string{{"type": "text", "text": `{"title":"My account","items":[]}`}}}
				}
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer upstream.Close()
			t.Setenv("BQBOT_WS_TEST", "fixture")
			started := make(chan *mcp.HTTPBackend, 1)
			rig := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
				backend, err := workspaceBackend(in)
				if err != nil {
					return err
				}
				started <- backend
				v, err := backend.CallExternal(ctx, "external_request_takeover", json.RawMessage(`{"target":"tab-B","reason":"请完成登录"}`))
				if err != nil {
					return err
				}
				content, _ := json.Marshal(v)
				emit(driver.Event{Kind: driver.EvText, Text: string(content)})
				return nil
			}})
			b := rig.bot("Web", "test", "")
			b.ApprovalMode = "full-auto"
			if err := rig.st.SaveBot(b); err != nil {
				t.Fatal(err)
			}
			cfg := store.ComputerConfig{BotID: b.ID, Provider: "workspace", URL: upstream.URL, TokenEnv: "BQBOT_WS_TEST", Enabled: true}
			if err := rig.st.SaveComputer(cfg); err != nil {
				t.Fatal(err)
			}
			if _, err := rig.h.Send(b, "open my account"); err != nil {
				t.Fatal(err)
			}
			backend := receive(t, started)
			var card *driver.ApprovalRequest
			for card == nil {
				card = receive(t, rig.ups).Approval
			}
			if card.Kind != "takeover" || card.Target != "tab-B" {
				t.Fatal(card)
			}
			finish := driver.ApprovalDecision{Outcome: "answer", Answer: "done"}
			if err := rig.h.Approve(b.ID, card.ID, finish); err == nil {
				t.Fatal("finished before opening")
			}
			if _, err := backend.CallExternal(context.Background(), "external_computer", json.RawMessage(`{"kind":"screenshot"}`)); err == nil {
				t.Fatal("agent read during takeover")
			}
			if _, err := rig.h.OpenTakeover(context.Background(), b.ID, "older-request"); err == nil {
				t.Fatal("opened stale request")
			}
			switch outcome {
			case "done", "reconfigured":
				if _, err := rig.h.OpenTakeover(context.Background(), b.ID, card.ID); err != nil {
					t.Fatal(err)
				}
				if outcome == "reconfigured" {
					cfg.Enabled = false
					if err := rig.st.SaveComputer(cfg); err != nil {
						t.Fatal(err)
					}
				}
				if err := rig.h.Approve(b.ID, card.ID, finish); err != nil {
					t.Fatal(err)
				}
			case "deny":
				if err := rig.h.Approve(b.ID, card.ID, driver.ApprovalDecision{Outcome: "deny"}); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				rig.h.Stop(b.ID)
			}
			done := rig.wait(b.ID)
			if outcome == "done" && (done.Err != nil || done.Reply == nil || !strings.Contains(done.Reply.Text, "My account")) {
				t.Fatal(done)
			}
			if outcome != "done" && done.Err == nil && outcome != "cancel" {
				t.Fatal("expected incomplete takeover", done)
			}
			mu.Lock()
			defer mu.Unlock()
			var want []string
			if outcome == "done" {
				want = []string{"browser_focus/tab-B", "browser_read/tab-B"}
			} else if outcome == "reconfigured" {
				want = []string{"browser_focus/tab-B"}
			}
			if !reflect.DeepEqual(observed, want) {
				t.Fatalf("desktop actions %q, want %q", observed, want)
			}
			if _, err := rig.h.OpenTakeover(context.Background(), b.ID, card.ID); err == nil {
				t.Fatal("replayed resolved request")
			}
		})
	}
}

func TestWorkspaceChatFilesRoundTrip(t *testing.T) {
	csv := []byte("col\n7\n")
	pdf := []byte("%PDF-1.7\nexample")
	var saved []byte
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("X-Workspace-Files", "1")
		switch r.URL.Query().Get("path") {
		case "sample.csv":
			if r.Method == "PUT" {
				if saved != nil {
					w.WriteHeader(409)
					return
				}
				saved, _ = io.ReadAll(r.Body)
				w.WriteHeader(201)
				return
			}
			w.Write(saved)
		case "downloads":
			io.WriteString(w, `[{"name":"report.pdf","kind":"file"},{"name":"later.crdownload","kind":"file"}]`)
		case "downloads/report.pdf":
			w.Write(pdf)
		default:
			t.Errorf("unexpected file access %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	t.Setenv("BQBOT_WS_TEST", "fixture")
	rig := newRig(t, &testDriver{run: func(ctx context.Context, in driver.TurnInput, emit func(driver.Event)) error {
		if len(in.Attachments) != 0 || !strings.Contains(in.Text, "sample.csv") || strings.Contains(in.Text, base64.StdEncoding.EncodeToString(csv)) {
			return errors.New("opaque file was not projected as a reference")
		}
		c, err := workspaceBackend(in)
		if err != nil {
			return err
		}
		call := func(args string) (string, error) {
			v, err := c.CallExternal(ctx, "external_workspace_files", json.RawMessage(args))
			b, _ := json.Marshal(v)
			return string(b), err
		}
		for _, invalid := range []string{`{"operation":"stage_attachment","message_id":"foreign","index":0}`, `{"operation":"attach_download","path":"downloads/later.crdownload"}`, `{"operation":"attach_download","path":"../other.pdf"}`} {
			if _, err := call(invalid); err == nil {
				return fmt.Errorf("accepted %s", invalid)
			}
		}
		for i := 0; i < 2; i++ {
			if _, err := call(`{"operation":"stage_attachment","index":0}`); err != nil {
				return err
			}
			if _, err := call(`{"operation":"attach_download","path":"downloads/report.pdf"}`); err != nil {
				return err
			}
		}
		listed, err := call(`{"operation":"list_downloads"}`)
		if err != nil || !strings.Contains(listed, "report.pdf") || strings.Contains(listed, "crdownload") {
			return fmt.Errorf("download list: %s %v", listed, err)
		}
		emit(driver.Event{Kind: driver.EvText, Text: "attached"})
		return nil
	}})
	b := rig.bot("Web", "test", "")
	b.ApprovalMode = "full-auto"
	if err := rig.st.SaveBot(b); err != nil {
		t.Fatal(err)
	}
	if err := rig.st.SaveComputer(store.ComputerConfig{BotID: b.ID, Provider: "workspace", URL: upstream.URL, TokenEnv: "BQBOT_WS_TEST", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	attachment := driver.Attachment{Name: "sample.csv", MIME: driver.FileMIME, Data: base64.StdEncoding.EncodeToString(csv)}
	if _, err := rig.h.Submit(b, "use the attachment", []driver.Attachment{attachment}, "queue"); err != nil {
		t.Fatal(err)
	}
	done := rig.wait(b.ID)
	if done.Err != nil || !bytes.Equal(saved, csv) {
		t.Fatal(done.Err, saved)
	}
	msgs, err := rig.st.Transcript(b.ID)
	if err != nil || len(msgs) != 2 || len(msgs[1].Attachments) != 1 {
		t.Fatal(err, msgs)
	}
	f := msgs[1].Attachments[0]
	if f.Name != "report.pdf" || f.MIME != driver.FileMIME || f.Data != base64.StdEncoding.EncodeToString(pdf) {
		t.Fatal(f)
	}
	for _, m := range modelHistory(msgs, &turn{}, true) {
		if len(m.Attachments) != 0 || !strings.Contains(m.Text, "message_id=") {
			t.Fatal("invalid file history", m)
		}
	}
}
