package driver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPiRPCSharedWorkspaceKeepsGrantsIndependent(t *testing.T) {
	bin, dir, log := piRPCFake(t, "parallel")
	start := func(name string) (context.CancelFunc, <-chan error) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- (&Pi{Bin: bin}).Run(ctx, TurnInput{Dir: dir, Text: name, MCP: &MCPServer{Command: "bqbot", Args: []string{"mcp", name}}}, func(Event) {})
		}()
		return cancel, done
	}
	cancelA, doneA := start("test-path-a")
	defer cancelA()
	cancelB, doneB := start("test-path-b")
	defer cancelB()
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(log)
		if strings.Count(string(data), `"id":"bqbot-prompt"`) == 2 &&
			strings.Contains(string(data), `"test_grant":"test-path-a"`) &&
			strings.Contains(string(data), `"test_grant":"test-path-b"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("both independent prompts must start before either finishes")
		}
		time.Sleep(time.Millisecond)
	}
	cfg := read(t, filepath.Join(dir, ".pi", "mcp.json"))
	if strings.Contains(cfg, "test-path-") || !strings.Contains(cfg, "${BQBOT_PI_GRANT_FILE}") {
		t.Fatal("workspace did not use a process-scoped grant")
	}
	for i, task := range []struct {
		cancel context.CancelFunc
		done   <-chan error
	}{{cancelA, doneA}, {cancelB, doneB}} {
		if i == 1 {
			select {
			case <-task.done:
				t.Fatal("stopping one Pi process stopped its peer")
			default:
			}
		}
		task.cancel()
		select {
		case err := <-task.done:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Pi did not stop")
		}
	}
}
