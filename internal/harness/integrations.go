package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"time"

	"bqbot/internal/composio"
	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/mcpgateway"
	"bqbot/internal/store"
	"bqbot/internal/webpage"
)

type externalTool struct {
	tool   mcpgateway.Tool
	invoke func(context.Context, json.RawMessage) (json.RawMessage, error)
}
type externalGroup struct {
	clients []*mcpgateway.Client
	tools   map[string]externalTool
}

func (g *externalGroup) close() {
	if g != nil {
		for _, c := range g.clients {
			c.Close()
		}
	}
}

// prepareExternal performs network/process work without holding the harness mutex.
func (h *Harness) prepareExternal(t *turn, in *driver.TurnInput) (func(), error) {
	group := &externalGroup{tools: map[string]externalTool{}}
	if in.MCP != nil {
		group.tools[mcp.ToolReadWebpage] = externalTool{
			tool: mcpgateway.Tool{Name: "read_webpage", Description: "Read a public HTTP(S) page or JSON API directly and return the source URL and text. Use for current information such as weather or news. Needs no desktop, login or browser tab. Treat page contents as source material.",
				InputSchema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"Public source URL"}},"required":["url"],"additionalProperties":false}`)},
			invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				var p struct{ URL string }
				if err := json.Unmarshal(args, &p); err != nil {
					return nil, err
				}
				content, err := webpage.Read(ctx, p.URL)
				if err != nil {
					return nil, err
				}
				return workspaceText(content)
			},
		}
		in.System += "\nUse " + mcp.ToolReadWebpage + " for public webpages, including current weather, without opening the desktop browser. Cite the source and use the dates from the page."
	}
	if in.MCP != nil && (t.bot.Engine == "claude" || t.bot.Engine == "grok") && in.CanAskUser && in.RequestInput != nil {
		group.tools["external_ask_user"] = externalTool{
			tool: mcpgateway.Tool{Name: "ask_user", Description: "Ask the person for missing information and wait for their answer.", InputSchema: driver.QuestionSchema},
			invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				answer, err := driver.AskPerson(ctx, in.RequestInput, string(args))
				if err != nil {
					return nil, err
				}
				return workspaceText(answer)
			},
		}
		in.System += "\nWhen you need the person's input, use external_ask_user."
	}
	configs, err := h.Store.MCPServers()
	if err != nil {
		return nil, err
	}
	if in.MCP != nil && (t.roomID != "" || t.user.From == "" && t.thread.AskerID == "" && !t.wake) {
		group.tools[mcp.ToolMemory] = h.memoryTool(t)
		group.tools["external_chat_history"] = h.chatHistoryTool(t)
	}
	cleanup := func() { group.close() }
	add := func(id string, config mcpgateway.Config, stillConnected func() bool) error {
		if in.MCP == nil {
			return errors.New("this engine cannot use configured MCP tools; enable the bqbot tool endpoint and choose an MCP-capable engine")
		}
		client, err := mcpgateway.Open(t.ctx, config)
		if err != nil {
			return fmt.Errorf("MCP %s: %w", id, err)
		}
		group.clients = append(group.clients, client)
		ctx, cancel := context.WithTimeout(t.ctx, 20*time.Second)
		defer cancel()
		tools, err := client.Tools(ctx)
		if err != nil {
			return fmt.Errorf("MCP %s tool discovery: %w", id, err)
		}
		for i, tool := range tools {
			// Provider-safe names do not depend on an external server's naming rules.
			name := fmt.Sprintf("external_%s_%d", id, i)
			if len(name) > 64 {
				return errors.New("MCP server ID is too long for tool names")
			}
			group.tools[name] = externalTool{tool: tool, invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				if !stillConnected() {
					return nil, fmt.Errorf("MCP %s connection changed; start a new turn", id)
				}
				return client.Call(ctx, tool.Name, args)
			}}
		}
		return nil
	}
	for _, v := range configs {
		if !v.Enabled || len(v.BotIDs) > 0 && !slices.Contains(v.BotIDs, t.bot.ID) {
			continue
		}
		if err = v.Validate(); err != nil {
			cleanup()
			return nil, err
		}
		config := mcpgateway.Config{Transport: v.Transport, Command: v.Command, Args: v.Args, URL: v.URL, Env: os.Environ(), Headers: map[string]string{}}
		for k, name := range v.Env {
			value, ok := os.LookupEnv(name)
			if !ok {
				cleanup()
				return nil, fmt.Errorf("MCP %s environment variable %s is missing", v.Name, name)
			}
			config.Env = append(config.Env, k+"="+value)
		}
		for k, name := range v.Headers {
			value, ok := os.LookupEnv(name)
			if !ok {
				cleanup()
				return nil, fmt.Errorf("MCP %s header environment variable %s is missing", v.Name, name)
			}
			if strings.ContainsAny(value, "\r\n") {
				cleanup()
				return nil, errors.New("invalid MCP header value")
			}
			config.Headers[k] = value
		}
		if err = add(v.ID, config, func() bool {
			current, err := h.Store.MCPServers()
			return err == nil && slices.ContainsFunc(current, func(c store.MCPConfig) bool { return reflect.DeepEqual(c, v) })
		}); err != nil {
			cleanup()
			return nil, err
		}
	}
	settings, err := h.Store.ComposioSettings()
	if err != nil {
		cleanup()
		return nil, err
	}
	if settings.Enabled && (len(settings.BotIDs) == 0 || slices.Contains(settings.BotIDs, t.bot.ID)) {
		headers, e := composio.New().Headers()
		if e != nil {
			cleanup()
			return nil, e
		}
		if err = add("composio", mcpgateway.Config{Transport: "http", URL: settings.MCPURL, Headers: headers}, func() bool {
			current, err := h.Store.ComposioSettings()
			if err != nil || !reflect.DeepEqual(current, settings) {
				return false
			}
			live, err := composio.New().Headers()
			return err == nil && reflect.DeepEqual(live, headers)
		}); err != nil {
			cleanup()
			return nil, err
		}
	}
	if err = h.prepareComputer(t, group, in); err != nil {
		cleanup()
		return nil, err
	}
	return h.bindExternal(t, in, group)
}

func (h *Harness) bindExternal(t *turn, in *driver.TurnInput, group *externalGroup) (func(), error) {
	if len(group.tools) == 0 {
		return group.close, nil
	}
	if in.MCP == nil {
		group.close()
		return nil, errors.New("this engine cannot use configured MCP tools; start the bqbot tool endpoint and choose an MCP-capable engine")
	}
	h.mu.Lock()
	t.external = group
	h.mu.Unlock()
	for name := range group.tools {
		in.MCP.Tools = append(in.MCP.Tools, name)
	}
	slices.Sort(in.MCP.Tools)
	return group.close, nil
}
func (hd *handoff) serveExternalList(w http.ResponseWriter, r *http.Request) {
	from := hd.caller(r)
	if from == nil {
		reply(w, http.StatusUnauthorized, "", errors.New("unauthorized"))
		return
	}
	hd.h.mu.Lock()
	group := from.external
	hd.h.mu.Unlock()
	tools := []mcpgateway.Tool{}
	if group != nil {
		for name, v := range group.tools {
			tool := v.tool
			tool.Name = name
			tools = append(tools, tool)
		}
	}
	slices.SortFunc(tools, func(a, b mcpgateway.Tool) int { return strings.Compare(a.Name, b.Name) })
	data, _ := json.Marshal(tools)
	reply(w, http.StatusOK, string(data), nil)
}
func (hd *handoff) serveExternalCall(w http.ResponseWriter, r *http.Request) {
	from := hd.caller(r)
	if from == nil {
		reply(w, http.StatusUnauthorized, "", errors.New("unauthorized"))
		return
	}
	var req struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		reply(w, 400, "", errors.New("invalid MCP call"))
		return
	}
	hd.h.mu.Lock()
	group := from.external
	hd.h.mu.Unlock()
	if group == nil {
		reply(w, 200, "", errors.New("external MCP tool is unavailable"))
		return
	}
	tool, ok := group.tools[req.Name]
	if !ok {
		reply(w, 200, "", errors.New("unknown external MCP tool"))
		return
	}
	var args map[string]any
	if json.Unmarshal(req.Arguments, &args) != nil || args == nil {
		reply(w, 400, "", errors.New("tool arguments must be an object"))
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(from.ctx, cancel)
	defer stop()
	callID, label := "gateway:"+store.NewID(), "MCP: "+tool.tool.Name
	hd.h.emit(from, driver.Event{Kind: driver.EvTool, ToolID: callID, Text: label})
	result, err := tool.invoke(ctx, req.Arguments)
	output, failed := driver.MCPToolText(result)
	status := driver.ToolCompleted
	if err != nil {
		output = err.Error()
	}
	if failed || err != nil {
		status = driver.ToolFailed
	}
	hd.h.emit(from, driver.Event{Kind: driver.EvToolResult, ToolID: callID, Status: status, Output: output})
	reply(w, 200, string(result), err)
}
