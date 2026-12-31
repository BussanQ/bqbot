package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"bqbot/internal/mcp"
)

// Pi runs the coding agent RPC protocol using a per-turn tool catalog.
type Pi struct {
	Bin string // "" is "pi"
}

func (d *Pi) Name() string { return "pi" }

// SupportsSteering reports that active turns accept additional text.
func (*Pi) SupportsSteering() bool { return true }

func (d *Pi) Binary() string {
	if d.Bin != "" {
		return d.Bin
	}
	return "pi"
}

// Args returns CLI options; commands and replies are JSON lines on stdin.
func (d *Pi) Args(in TurnInput) []string {
	args := []string{"--mode", "rpc", "--no-extensions"}
	if in.MCP != nil {
		// An mcp__ entry limits MCP tools to the ones named; --approve
		// trusts the bot's folder, where Run wrote .pi/mcp.json.
		args = append(args, "--extension", "builtin:mcp", "--tools", "read,grep,find,ls,"+strings.Join(mcpToolNames(in.MCP), ","), "--approve")
	} else {
		args = append(args, "--tools", "read,grep,find,ls", "--no-mcp")
	}
	if in.Model != "" {
		args = append(args, "--model", in.Model)
	}
	if in.System != "" {
		args = append(args, "--append-system-prompt", in.System)
	}
	if in.Cursor != "" {
		// Resume existing state rather than silently creating a missing session.
		args = append(args, "--session", in.Cursor)
	}
	if in.Effort != "" {
		args = append(args, "--thinking", in.Effort)
	}
	return args
}

// Pi discovers MCP servers in the working directory. All workers use the
// same launcher; only the child process environment identifies its turn.
func writeMCPConfig(dir string, server *MCPServer) error {
	if server == nil {
		return nil
	} // --no-mcp ignores this file
	if len(server.Args) != 2 || server.Args[0] != "mcp" || server.Args[1] == "" {
		return errors.New("invalid Pi turn grant")
	}
	content, err := json.MarshalIndent(map[string]any{
		"autoEnableCodemode": false,
		"mcpServers": map[string]any{mcp.Server: map[string]any{
			"command":  server.Command,
			"args":     []string{"mcp", "--pi-turn"},
			"env":      map[string]string{mcp.PiGrantEnv: "${" + mcp.PiGrantEnv + "}"},
			"exposure": "direct",
			"timeout":  int(mcp.ToolTimeout.Seconds()),
		}},
	}, "", "  ")
	if err != nil {
		return err
	}
	root := filepath.Join(dir, ".pi")
	path := filepath.Join(root, "mcp.json")
	if prev, err := os.ReadFile(path); err == nil && bytes.Equal(prev, content) {
		return nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(root, ".mcp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(content)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (d *Pi) Run(ctx context.Context, in TurnInput, emit func(Event)) error {
	return d.runRPC(ctx, in, emit)
}

type piLine struct {
	Type    string `json:"type"`
	ID      string `json:"id"` // of the session header
	Message *struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		Stop    string          `json:"stopReason"`
		Error   string          `json:"errorMessage"`
	} `json:"message"`
	Update *struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	} `json:"assistantMessageEvent"`
	ToolName      string          `json:"toolName"`
	ToolCallID    string          `json:"toolCallId"`
	PartialResult json.RawMessage `json:"partialResult"`
	Result        json.RawMessage `json:"result"`
	IsError       bool            `json:"isError"`
	Args          map[string]any  `json:"args"`
	Success       bool            `json:"success"`
	FinalError    string          `json:"finalError"`
}

type piParser struct {
	emit       func(Event)
	sawDelta   bool // text deltas came for the assistant message in progress
	inThinking bool
	lastErr    string
	settled    bool
}

func (p *piParser) line(b []byte) error {
	var m piLine
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	switch m.Type {
	case "session":
		if m.ID != "" {
			p.emit(Event{Kind: EvSession, Cursor: m.ID})
		}
	case "message_start":
		if m.Message != nil && m.Message.Role == "assistant" {
			p.sawDelta = false
			p.inThinking = false
		}
	case "message_update":
		if u := m.Update; u != nil {
			if (u.Type == "thinking_start" || u.Type == "thinking_delta") && !p.inThinking {
				p.inThinking = true
				p.emit(Event{Kind: EvThinking})
			} else if u.Type == "text_delta" && u.Delta != "" {
				p.inThinking = false
				p.sawDelta = true
				p.emit(Event{Kind: EvText, Text: u.Delta})
			}
		}
	case "message_end":
		msg := m.Message
		if msg == nil || msg.Role != "assistant" {
			return nil
		}
		switch msg.Stop {
		case "error":
			p.lastErr = msg.Error
			if p.lastErr == "" {
				p.lastErr = "the model returned an error"
			}
			return nil
		case "aborted":
			p.lastErr = "pi turn aborted"
			return nil
		}
		p.lastErr = ""
		if !p.sawDelta {
			var blocks []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}
			if json.Unmarshal(msg.Content, &blocks) == nil {
				for _, c := range blocks {
					if c.Type == "text" && c.Text != "" {
						p.emit(Event{Kind: EvText, Text: c.Text})
					}
				}
			}
		}
		p.emit(Event{Kind: EvBreak})
	case "tool_execution_start":
		p.inThinking = false
		p.emit(Event{Kind: EvTool, ToolID: m.ToolCallID, Text: toolLabel(m.ToolName, m.Args)})
	case "tool_execution_update":
		output, _ := MCPToolText(m.PartialResult)
		p.emit(Event{Kind: EvToolResult, ToolID: m.ToolCallID, Text: m.ToolName, Status: ToolRunning, Output: output})
	case "tool_execution_end":
		output, failed := MCPToolText(m.Result)
		p.emit(Event{Kind: EvToolResult, ToolID: m.ToolCallID, Text: m.ToolName, Status: resultStatus(m.IsError || failed), Output: output})
	case "auto_retry_end":
		if !m.Success && m.FinalError != "" {
			p.lastErr = m.FinalError
		}
	case "agent_settled":
		p.settled = true
	}
	return nil
}
