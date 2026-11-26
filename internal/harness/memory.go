package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"bqbot/internal/mcpgateway"
	"bqbot/internal/store"
)

// memoryTool binds the notebook at grant time. Group requests can change
// shared room notes, private requests can change only this bot's notes.
func (h *Harness) memoryTool(t *turn) externalTool {
	scope, label := store.BotMemoryPrefix+t.bot.ID, "this bot's long-term memory across its chats"
	if t.roomID != "" {
		scope, label = t.roomID, "this group's shared notes"
	}
	tool := mcpgateway.Tool{Name: "管理记忆",
		Description: "When the user asks to remember a lasting preference, review a memory, correct it or forget it, use " + label + ". List to find an ID. Save without an ID to add a note, or with an ID to correct it. Forget requires an ID. Never save credentials.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"operation":{"type":"string","enum":["list","save","forget"]},"id":{"type":"string"},"text":{"type":"string"}},"required":["operation"],"additionalProperties":false}`),
	}
	return externalTool{tool: tool, invoke: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
		var req struct{ Operation, ID, Text string }
		dec := json.NewDecoder(bytes.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return nil, errors.New("无效的记忆操作")
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() != nil || t.ctx.Err() != nil || h.running[t.bot.ID] != t {
			return nil, context.Canceled
		}
		result := ""
		switch req.Operation {
		case "list":
			notes, err := h.Store.Memories(scope)
			if err != nil {
				return nil, err
			}
			data, err := json.Marshal(notes)
			if err != nil {
				return nil, err
			}
			result = string(data)
		case "save":
			id, err := h.Store.Remember(scope, req.ID, req.Text)
			if err != nil {
				return nil, err
			}
			result = "已保存记忆 " + id
		case "forget":
			if err := h.Store.DeleteMemory(scope, req.ID); err != nil {
				return nil, err
			}
			result = "已删除记忆 " + req.ID
		default:
			return nil, errors.New("未知的记忆操作")
		}
		if req.Operation != "list" {
			h.metadataLocked(Update{BotID: t.bot.ID, RoomID: t.roomID})
		}
		return json.Marshal(map[string]any{"content": []map[string]string{{"type": "text", "text": result}}})
	}}
}
