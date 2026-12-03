package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"bqbot/internal/computer"
	"bqbot/internal/driver"
	"bqbot/internal/mcp"
	"bqbot/internal/mcpgateway"
	"bqbot/internal/store"
)

type workspaceTakeover struct {
	id, target string
	config     store.ComputerConfig
	opened     bool
}

func workspaceText(text string) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"content": []map[string]string{{"type": "text", "text": text}}})
}

func (h *Harness) workspaceStillConfigured(cfg store.ComputerConfig) error {
	current, err := h.Store.Computer(cfg.BotID)
	if err != nil || current != cfg {
		return errors.New("电脑配置已经改变，请重新开始任务")
	}
	return nil
}

func (h *Harness) addWorkspaceTools(t *turn, g *externalGroup, cfg store.ComputerConfig) {
	if t.user.From != "" || t.thread.AskerID != "" || t.wake || t.asker != "" {
		return
	}
	g.tools["external_workspace_files"] = externalTool{tool: mcpgateway.Tool{Name: "workspace_files",
		Description: "stage_attachment copies a user file from this conversation (zero-based index; message_id defaults to the current message) to the workspace. Optional path renames it. Use the returned path with browser_upload. list_downloads lists completed browser downloads. attach_download delivers a completed downloads/... file to this chat. Limit 6 MiB per file.",
		InputSchema: json.RawMessage(`{"type":"object","required":["operation"],"additionalProperties":false,"properties":{"operation":{"enum":["stage_attachment","list_downloads","attach_download"]},"message_id":{"type":"string"},"index":{"type":"integer","minimum":0},"path":{"type":"string","maxLength":1024}}}`)},
		invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
			release, err := t.workspaceUse.acquire(ctx)
			if err != nil {
				return nil, err
			}
			defer release()
			if err := h.workspaceStillConfigured(cfg); err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			return h.workspaceFiles(ctx, t, cfg, args)
		}}
	if t.revisit || t.roomID != "" && len(t.mentionedMembers) != 1 {
		return
	}
	g.tools[mcp.ToolTakeover] = externalTool{asksForTakeover: true, tool: mcpgateway.Tool{Name: "request_takeover",
		Description: "Pause this turn for the user to log in or finish a manual step in a specific tab from browser_tabs. Ask only for the task, never for passwords or codes in chat. Resumes with a fresh page read after the user finishes.",
		InputSchema: json.RawMessage(`{"type":"object","required":["target","reason"],"additionalProperties":false,"properties":{"target":{"type":"string","minLength":1,"maxLength":128},"reason":{"type":"string","minLength":1,"maxLength":500}}}`)},
		invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
			var a struct{ Target, Reason string }
			if json.Unmarshal(args, &a) != nil || a.Target == "" || len(a.Target) > 128 || strings.TrimSpace(a.Reason) == "" || len([]rune(a.Reason)) > 500 {
				return nil, errors.New("请选择标签页并说明接管原因")
			}
			if !t.workspaceUse.takeover.TryLock() {
				return nil, errors.New("工作区有操作正在进行，请稍后请求接管")
			}
			defer t.workspaceUse.takeover.Unlock()
			if err := h.workspaceStillConfigured(cfg); err != nil {
				return nil, err
			}
			req := driver.ApprovalRequest{ID: store.NewID(), Kind: "takeover", Target: a.Target, Question: a.Reason}
			h.mu.Lock()
			t.takeover = &workspaceTakeover{id: req.ID, target: a.Target, config: cfg}
			h.mu.Unlock()
			defer func() { h.mu.Lock(); t.takeover = nil; h.mu.Unlock() }()
			ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			decision, err := h.approval(ctx, t, req)
			if err != nil {
				return nil, err
			}
			if decision.Outcome != "answer" {
				return nil, errors.New("用户已拒绝接管，停止此步骤")
			}
			if err = h.workspaceStillConfigured(cfg); err != nil {
				return nil, err
			}
			result, err := computer.ExecuteWithStore(ctx, cfg, computer.Action{Kind: "browser_read", Target: a.Target}, nil, h.Store)
			if err != nil {
				return nil, err
			}
			return workspaceText(result.Text)
		}}
}

// TakeoverComputer pins a viewer to the workspace for an opened, pending request.
func (h *Harness) TakeoverComputer(bot, id string) (store.ComputerConfig, error) {
	h.mu.Lock()
	t := h.approvalTurnLocked(bot, id)
	if t == nil || t.ctx.Err() != nil || t.takeover == nil || t.takeover.id != id || t.pending[id] == nil || !t.takeover.opened {
		h.mu.Unlock()
		return store.ComputerConfig{}, errors.New("接管请求已结束或尚未打开")
	}
	cfg := t.takeover.config
	h.mu.Unlock()
	return cfg, h.workspaceStillConfigured(cfg)
}

// OpenTakeover focuses only the tab named by a still-pending request.
func (h *Harness) OpenTakeover(ctx context.Context, bot, id string) (store.ComputerConfig, error) {
	h.mu.Lock()
	t := h.approvalTurnLocked(bot, id)
	if t == nil || t.ctx.Err() != nil || t.takeover == nil || t.takeover.id != id || t.pending[id] == nil {
		h.mu.Unlock()
		return store.ComputerConfig{}, errors.New("接管请求已结束")
	}
	task := t.takeover
	h.mu.Unlock()
	if err := h.workspaceStillConfigured(task.config); err != nil {
		return store.ComputerConfig{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(t.ctx, cancel)
	defer stop()
	_, err := computer.ExecuteWithStore(ctx, task.config, computer.Action{Kind: "browser_focus", Target: task.target}, nil, h.Store)
	if err != nil {
		return store.ComputerConfig{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if t.takeover != task || t.pending[id] == nil || t.ctx.Err() != nil {
		return store.ComputerConfig{}, errors.New("接管请求已结束")
	}
	task.opened = true
	return task.config, nil
}

func (h *Harness) userAttachment(t *turn, id string, index *int) (driver.Attachment, error) {
	var empty driver.Attachment
	if index == nil || *index < 0 {
		return empty, errors.New("请选择消息及附件序号")
	}
	m := t.user
	if id != "" && id != m.ID {
		var history []store.Message
		var err error
		if t.roomID != "" {
			history, err = h.Store.RoomTranscript(t.roomID)
		} else {
			history, err = h.Store.ThreadTranscript(t.thread.ID)
		}
		if err != nil {
			return empty, err
		}
		pos := slices.IndexFunc(history, func(v store.Message) bool { return v.ID == id })
		if pos < 0 {
			return empty, errors.New("此对话中没有该附件")
		}
		m = history[pos]
	}
	if m.Role != "user" || m.From != "" || *index >= len(m.Attachments) {
		return empty, errors.New("请选择此对话中的用户附件")
	}
	return m.Attachments[*index], nil
}

func completedDownload(name string) bool {
	return driver.ValidFileName(name) && !strings.HasPrefix(name, ".") && !strings.HasSuffix(strings.ToLower(name), ".crdownload") && !strings.HasSuffix(strings.ToLower(name), ".part")
}

func (h *Harness) workspaceFiles(ctx context.Context, t *turn, cfg store.ComputerConfig, args json.RawMessage) (json.RawMessage, error) {
	var a struct {
		Operation string
		MessageID string `json:"message_id"`
		Index     *int
		Path      string
	}
	if json.Unmarshal(args, &a) != nil {
		return nil, errors.New("无效的文件操作")
	}
	request := func(method, resource, name string, data []byte, limit int64) ([]byte, int, error) {
		resp, err := computer.WorkspaceFileRequest(ctx, h.Store, cfg, method, resource, name, bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, 0, err
		}
		defer resp.Body.Close()
		if resp.Header.Get("X-Workspace-Files") != "1" {
			return nil, resp.StatusCode, fmt.Errorf("工作区文件服务不可用（HTTP %d）", resp.StatusCode)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, resp.StatusCode, fmt.Errorf("工作区文件操作失败（HTTP %d）", resp.StatusCode)
		}
		v, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if int64(len(v)) > limit {
			return nil, resp.StatusCode, errors.New("文件或列表超出大小限制")
		}
		return v, resp.StatusCode, err
	}
	switch a.Operation {
	case "stage_attachment":
		file, err := h.userAttachment(t, a.MessageID, a.Index)
		if err != nil {
			return nil, err
		}
		name := a.Path
		if name == "" {
			name = file.Name
		}
		if !driver.ValidFileName(name) {
			return nil, errors.New("上传附件需要单个文件名")
		}
		if len(file.Data) > 8<<20 {
			return nil, errors.New("附件超过 6 MiB")
		}
		data, err := base64.StdEncoding.DecodeString(file.Data)
		if err != nil {
			return nil, err
		}
		_, status, err := request("PUT", "content", name, data, 1024)
		if status == http.StatusConflict {
			existing, _, readErr := request("GET", "content", name, nil, 6<<20)
			if readErr != nil || !bytes.Equal(existing, data) {
				return nil, errors.New("工作区有同名文件，请提供新的文件名")
			}
			err = nil
		}
		if err != nil {
			return nil, err
		}
		return workspaceText(name)
	case "list_downloads":
		raw, _, err := request("GET", "list", "downloads", nil, 1<<20)
		if err != nil {
			return nil, err
		}
		type fileEntry struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
			Size int64  `json:"size"`
		}
		var entries []fileEntry
		if err = json.Unmarshal(raw, &entries); err != nil {
			return nil, err
		}
		entries = slices.DeleteFunc(entries, func(v fileEntry) bool { return v.Kind != "file" || !completedDownload(v.Name) })
		data, _ := json.Marshal(entries)
		return workspaceText(string(data))
	case "attach_download":
		name := path.Base(a.Path)
		if !fs.ValidPath(a.Path) || path.Dir(a.Path) != "downloads" || !completedDownload(name) {
			return nil, errors.New("请选择 downloads 中已完成的文件")
		}
		data, _, err := request("GET", "content", a.Path, nil, 6<<20)
		if err != nil {
			return nil, err
		}
		file := driver.Attachment{Name: name, MIME: driver.FileMIME, Data: base64.StdEncoding.EncodeToString(data)}
		h.mu.Lock()
		defer h.mu.Unlock()
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !slices.Contains(t.reply.Attachments, file) {
			size, count := len(file.Data), 1
			for _, v := range t.reply.Attachments {
				if v.MIME == driver.FileMIME {
					size += len(v.Data)
					count++
				}
			}
			if size > 16<<20 || count > 8 {
				return nil, errors.New("本条回复的附件已达上限")
			}
			t.reply.Attachments = append(t.reply.Attachments, file)
			t.output = true
			if err = h.publishLocked(t, Update{BotID: t.bot.ID, Busy: true, Reply: clone(t.reply)}); err != nil {
				return nil, err
			}
		}
		return workspaceText("已添加到对话：" + name)
	default:
		return nil, errors.New("未知的工作区文件操作")
	}
}
