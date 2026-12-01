package computer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"bqbot/internal/store"
)

func TestWorkspaceDiagnosticFailures(t *testing.T) {
	for _, tc := range []struct{ name, auth, shot string }{
		{"invalid token", "failed", "skipped"}, {"unprotected", "failed", "skipped"}, {"wrong endpoint", "failed", "skipped"}, {"no desktop", "passed", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.name == "invalid token" || tc.name != "unprotected" && r.Header.Get("Authorization") != "Bearer fixture" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if tc.name == "wrong endpoint" {
					w.Write([]byte("status ok"))
					return
				}
				var req struct {
					ID     json.RawMessage
					Method string
				}
				json.NewDecoder(r.Body).Decode(&req)
				if len(req.ID) == 0 {
					w.WriteHeader(202)
					return
				}
				var result any = map[string]any{}
				if req.Method == "initialize" {
					result = map[string]string{"protocolVersion": "2025-06-18"}
				}
				if req.Method == "tools/call" {
					result = map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": "desktop offline"}}}
				}
				json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer server.Close()
			t.Setenv("BQBOT_DIAGNOSTIC_TEST", "fixture")
			result := DiagnoseWorkspace(context.Background(), store.ComputerConfig{BotID: "probe", Provider: "workspace", Enabled: true, URL: server.URL, TokenEnv: "BQBOT_DIAGNOSTIC_TEST"}, nil)
			if result.Auth.State != tc.auth || result.Screenshot.State != tc.shot {
				t.Fatal(result)
			}
		})
	}
}
