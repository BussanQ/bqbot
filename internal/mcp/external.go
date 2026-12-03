package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// ToolMemory manages the notebook bound to the current turn.
const ToolMemory = "manage_memory"

// ToolReadWebpage reads public HTTP(S) text without a configured desktop.
const ToolReadWebpage = "external_read_webpage"

// ToolTakeover pauses agent actions while a person controls the workspace.
const ToolTakeover = "external_request_takeover"

// IsTurnTool reports tools discovered through the active turn's gateway.
func IsTurnTool(name string) bool {
	return name == ToolMemory || strings.HasPrefix(name, "external_")
}

// ExternalBackend exposes only tools discovered for the authenticated turn.
type ExternalBackend interface {
	ExternalTools(context.Context) ([]map[string]any, error)
	CallExternal(context.Context, string, json.RawMessage) (map[string]any, error)
}

func (c *HTTPBackend) ExternalTools(ctx context.Context) ([]map[string]any, error) {
	text, err := c.post(ctx, "/external/list", struct{}{})
	if err != nil {
		return nil, err
	}
	var tools []map[string]any
	err = json.Unmarshal([]byte(text), &tools)
	return tools, err
}
func (c *HTTPBackend) CallExternal(ctx context.Context, name string, args json.RawMessage) (map[string]any, error) {
	text, err := c.post(ctx, "/external/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if json.Unmarshal([]byte(text), &result) != nil {
		return nil, errors.New("invalid external MCP result")
	}
	return result, nil
}
func listTools(ctx context.Context, b Backend) (map[string]any, error) {
	base := toolList
	if _, supportsThreads := b.(ThreadBackend); !supportsThreads {
		base = map[string]any{"tools": toolList["tools"].([]any)[:2]}
	}
	external, ok := b.(ExternalBackend)
	if !ok {
		return base, nil
	}
	tools, err := external.ExternalTools(ctx)
	if err != nil {
		return nil, err
	}
	all := append([]any{}, base["tools"].([]any)...)
	for _, tool := range tools {
		all = append(all, tool)
	}
	return map[string]any{"tools": all}, nil
}
func callExternal(ctx context.Context, b Backend, params json.RawMessage) (map[string]any, bool) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if json.Unmarshal(params, &p) != nil || !IsTurnTool(p.Name) {
		return nil, false
	}
	external, ok := b.(ExternalBackend)
	if !ok {
		return toolResult("", errors.New("external tools unavailable")), true
	}
	result, err := external.CallExternal(ctx, p.Name, p.Arguments)
	if err != nil {
		return toolResult("", err), true
	}
	return result, true
}
