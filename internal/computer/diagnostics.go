package computer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"bqbot/internal/store"
)

// DiagnosticStep reports an independently observable workspace capability.
type DiagnosticStep struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
}

// WorkspaceDiagnostics contains the two server-side checks. A received video
// frame on the viewing device is required for the separate media check.
type WorkspaceDiagnostics struct {
	Auth       DiagnosticStep `json:"auth"`
	Screenshot DiagnosticStep `json:"screenshot"`
}

// DiagnoseWorkspace verifies that the saved endpoint requires the configured credential and can return a frame.
func DiagnoseWorkspace(ctx context.Context, c store.ComputerConfig, st *store.Store) WorkspaceDiagnostics {
	out := WorkspaceDiagnostics{Screenshot: DiagnosticStep{"skipped", "待 Bridge 鉴权通过"}}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cfg, token, err := workspaceConnection(c, st)
	if err != nil {
		out.Auth = DiagnosticStep{"failed", err.Error()}
		return out
	}
	ping := map[string]any{"jsonrpc": "2.0", "method": "ping", "id": 1}
	raw, err := request(ctx, cfg, token, "POST", "/mcp", ping, 4096)
	if err != nil {
		out.Auth = DiagnosticStep{"failed", err.Error() + "，请检查 HTTPS 地址、反向代理和令牌"}
		return out
	}
	var pong struct {
		JSONRPC string
		ID      int
		Result  map[string]any
		Error   json.RawMessage
	}
	if json.Unmarshal(raw, &pong) != nil || pong.JSONRPC != "2.0" || pong.ID != 1 || pong.Result == nil || len(pong.Error) != 0 {
		out.Auth = DiagnosticStep{"failed", "端点没有返回 Workspace Bridge 的 MCP 响应"}
		return out
	}
	_, err = request(ctx, cfg, "", "POST", "/mcp", ping, 4096)
	var status computerHTTPStatus
	if err == nil {
		out.Auth = DiagnosticStep{"failed", "端点接受无令牌请求，请检查 Bridge 鉴权"}
		return out
	}
	if !errors.As(err, &status) || (status != http.StatusUnauthorized && status != http.StatusForbidden) {
		out.Auth = DiagnosticStep{"failed", "无法确认端点拒绝无令牌请求"}
		return out
	}
	out.Auth = DiagnosticStep{"passed", "Bridge 接受已配置的令牌，并拒绝无令牌请求"}
	result, err := workspaceAction(ctx, cfg, token, Action{Kind: "screenshot"})
	if err != nil {
		out.Screenshot = DiagnosticStep{"failed", err.Error()}
		return out
	}
	out.Screenshot = DiagnosticStep{"passed", fmt.Sprintf("收到 %d × %d 像素截图", result.Width, result.Height)}
	return out
}
