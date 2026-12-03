package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetiredApprovalProtocol(t *testing.T) {
	catalog, _ := json.Marshal(toolList)
	if strings.Contains(string(catalog), "approve_tool") {
		t.Fatal("approval tool is advertised")
	}
	result := call(context.Background(), nil, json.RawMessage(`{"name":"approve_tool","arguments":{"tool_name":"Edit","input":{}}}`))
	if result["isError"] != true {
		t.Fatal(result)
	}
	path := filepath.Join(t.TempDir(), "old-grant")
	if err := os.WriteFile(path, []byte(`{"url":"http://127.0.0.1","token":"test","approval_only":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Main([]string{path}); err == nil {
		t.Fatal("retired grant was accepted as a tool grant")
	}
}
