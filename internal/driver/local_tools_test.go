package driver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBuiltinLocalTools(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	// The helper also advertises "read". The local name must be unambiguous.
	log := filepath.Join(dir, "mcp-called")
	t.Setenv("BQBOT_TEST_TOOL_CALL", log)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	calls := []struct{ name, args, want string }{
		{"write", `{"path":"src/file.txt","content":"first\nsecond\n"}`, "Wrote"},
		{"edit", `{"path":"src/file.txt","old_string":"first","new_string":"你好"}`, "Wrote"},
		{"read", `{"path":"src/file.txt","offset":1,"limit":1}`, "你好\n"},
		{"glob", `{"pattern":"**/*.txt"}`, "file.txt"},
		{"grep", `{"pattern":"^SECOND$","include":"*.txt","ignore_case":true}`, "file.txt:2:second"},
		{"bash", `{"command":"cat file.txt","cwd":"src"}`, "你好\nsecond"},
		{"bash", `{"command":"printf failed >&2; exit 7"}`, "Tool failed: exit status 7\nfailed"},
		{"write", `{"path":"blocked","content":"oops"}`, "Tool failed: disconnected"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []providerMessage
			Tools    []functionTool
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) < 2 {
			t.Error("invalid provider request", err)
			http.Error(w, "invalid request", 400)
			return
		}
		names := map[string]int{}
		for _, tool := range body.Tools {
			names[tool.Function.Name]++
		}
		for _, c := range calls {
			if names[c.name] != 1 {
				t.Errorf("wrong tool catalog %v", names)
			}
		}
		if len(body.Messages) == 2 {
			var batch []any
			for i, c := range calls {
				batch = append(batch, wireObject{"type": "function", "index": i, "id": fmt.Sprint(i), "function": wireObject{"name": c.name, "arguments": c.args}})
			}
			raw, _ := json.Marshal(batch)
			providerEvent(w, fmt.Sprintf(`{"choices":[{"delta":{"tool_calls":%s},"finish_reason":"tool_calls"}]}`, raw))
			return
		}
		if len(body.Messages) != 3+len(calls) {
			t.Error("missing tool results")
		} else {
			for i, c := range calls {
				m := body.Messages[3+i]
				if m.Role != "tool" || m.ToolID != fmt.Sprint(i) || !strings.Contains(fmt.Sprint(m.Content), c.want) {
					t.Errorf("%s: got %+v, want %q", c.name, m, c.want)
				}
			}
		}
		providerEvent(w, `{"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	checked := 0
	in := TurnInput{
		Text: "test", Dir: dir, Settings: EngineSettings{BaseURL: server.URL},
		MCP: &MCPServer{Command: exe, Args: []string{"-test.run=^TestBuiltinMCPHelper$"}},
		CheckLocalTools: func() error {
			checked++
			if checked == len(calls) {
				return errors.New("disconnected")
			}
			return nil
		},
		CanAskUser: true, RequestInput: func(context.Context, InputRequest) (InputReply, error) {
			t.Fatal("unexpected approval")
			return InputReply{}, nil
		},
	}
	events, err := collect(t, &Builtin{}, in)
	if err != nil || text(events) != "done" || checked != len(calls) {
		t.Fatal(err, events, checked)
	}
	results := 0
	for _, e := range events {
		if e.Kind == EvToolResult {
			if e.Text != calls[results].name || e.ToolID != fmt.Sprintf("0/%d", results) || e.Status != resultStatus(results >= 6) {
				t.Fatal(e)
			}
			results++
		}
	}
	if results != len(calls) {
		t.Fatal(results)
	}
	for _, name := range []string{log, filepath.Join(dir, "blocked")} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatal("unexpected side effect", name)
		}
	}
}

func TestLocalToolFiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	run := func(name, args string, fail bool) string {
		t.Helper()
		for _, tool := range localTools {
			if tool.name != name {
				continue
			}
			output, err := tool.run(t.Context(), dir, args)
			if (err != nil) != fail {
				t.Fatalf("%s %s: %q %v", name, args, output, err)
			}
			return output
		}
		t.Fatal("missing tool", name)
		return ""
	}
	run("write", `{"path":"~/a/b/test.txt","content":"one\none\n"}`, false)
	file := filepath.Join(dir, "a/b/test.txt")
	if err := os.Chmod(file, 0750); err != nil {
		t.Fatal(err)
	}
	original, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	run("edit", `{"path":"a/b/test.txt","old_string":"one","new_string":"x"}`, true)
	run("edit", `{"path":"a/b/test.txt","old_string":"missing","new_string":"x"}`, true)
	run("write", `{"path":"a/b/test.txt"}`, true)
	run("write", `{"path":"a/b/test.txt","content":"","extra":true}`, true)
	if got := read(t, file); got != "one\none\n" {
		t.Fatal(got)
	}
	run("edit", `{"path":"a/b/test.txt","old_string":"one","new_string":"二","replace_all":true}`, false)
	if got := run("read", `{"path":"a/b/test.txt","offset":2}`, false); got != "二\n" {
		t.Fatal(got)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != original.Mode().Perm() {
		t.Fatal(info, err)
	}
	for _, pattern := range []string{"*.txt", "a/**/test.txt", "**/b/**/test.?xt"} {
		if got := run("glob", fmt.Sprintf(`{"pattern":%q}`, pattern), false); !strings.Contains(got, file) {
			t.Fatal(got)
		}
	}
	if got := run("glob", `{"pattern":"b","path":"~"}`, false); !strings.Contains(got, filepath.Dir(file)) {
		t.Fatal(got)
	}
	run("read", `{"path":"a/b/test.txt","offset":0}`, true)
	run("glob", `{"pattern":"["}`, true)
	run("grep", `{"pattern":"["}`, true)
	if err := os.WriteFile(filepath.Join(dir, "bqbot-grant-test.json"), []byte("skip-me"), 0600); err != nil {
		t.Fatal(err)
	}
	run("read", `{"path":"bqbot-grant-test.json"}`, true)
	if got := run("grep", `{"pattern":"skip-me"}`, false); !strings.Contains(got, "No matches") {
		t.Fatal(got)
	}
}

func TestLocalBashLimits(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	t.Setenv("OPENAI_API_KEY", "test-secret")
	out, err := localBash(t.Context(), dir, bashArgs{Command: `printf '%s' "$OPENAI_API_KEY"; printf '%080000d' 1`})
	if err != nil || strings.Contains(out, "test-secret") || !strings.Contains(out, "truncated") || len(out) > maxLocalOutput+50 || !utf8.ValidString(out) {
		t.Fatal(err, len(out))
	}
	seconds := 1
	out, err = localBash(t.Context(), dir, bashArgs{Command: "printf started; sleep 10 | cat", Timeout: &seconds})
	if err == nil || !strings.Contains(err.Error(), "timed out") || out != "started" {
		t.Fatal(out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	timer := time.AfterFunc(100*time.Millisecond, cancel)
	defer timer.Stop()
	if _, err := localBash(ctx, dir, bashArgs{Command: "sleep 10"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
