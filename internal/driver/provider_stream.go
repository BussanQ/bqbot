package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

func providerStreamError() error {
	return fmt.Errorf("%w: 模型返回了错误或未完成的响应", ErrTurnFailed)
}

type nativeRound struct {
	calls      *apiToolRound
	hasTools   bool
	emit       func(Event)
	streamed   bool
	inThinking bool
}

func (r *nativeRound) thinking() {
	if !r.inThinking {
		r.inThinking = true
		r.emit(Event{Kind: EvThinking})
	}
}

func (r *nativeRound) text(s string) {
	if s != "" {
		r.inThinking = false
		r.streamed = true
		r.emit(Event{Kind: EvText, Text: s})
	}
}

// finish verifies the provider's completion signal before handing any call to the tool loop.
func (r *nativeRound) finish(protocol, reason string, output []json.RawMessage) error {
	var calls []apiToolCall
	var fallback strings.Builder
	for _, item := range output {
		var v struct {
			Type, ID, Name, Text, Arguments string
			CallID                          string `json:"call_id"`
			Input                           json.RawMessage
			Content                         []struct{ Type, Text string }
		}
		if json.Unmarshal(item, &v) != nil {
			return providerStreamError()
		}
		switch v.Type {
		case "text":
			fallback.WriteString(v.Text)
		case "message":
			for _, part := range v.Content {
				if part.Type == "refusal" {
					return providerStreamError()
				}
				if part.Type == "output_text" {
					fallback.WriteString(part.Text)
				}
			}
		case "function_call", "tool_use":
			id, args := v.CallID, v.Arguments
			if v.Type == "tool_use" {
				id, args = v.ID, string(v.Input)
			}
			if !r.hasTools || r.calls == nil || id == "" || len(id) > 256 || len(v.Name) > 128 || len(args) > 1<<20 || len(calls) >= 16 {
				return providerStreamError()
			}
			call := apiToolCall{ID: id, Type: "function"}
			call.Function.Name, call.Function.Arguments = v.Name, args
			calls = append(calls, call)
		}
	}
	if protocol == Responses {
		if reason != "completed" {
			return providerStreamError()
		}
	} else if (reason != "end_turn" && reason != "stop_sequence" && reason != "tool_use") || ((reason == "tool_use") != (len(calls) > 0)) {
		return providerStreamError()
	}
	if !r.streamed {
		r.text(fallback.String())
	}
	if len(calls) > 0 {
		r.calls.Calls = calls
		r.calls.Complete = true
		r.calls.Native = output
	}
	return nil
}

func readNativeRound(ctx context.Context, stream io.Reader, protocol string, calls *apiToolRound, hasTools bool, emit func(Event)) error {
	round := nativeRound{calls: calls, hasTools: hasTools, emit: emit}
	if protocol == AnthropicMessages {
		s := anthropicStream{round: &round}
		return readProviderEvents(ctx, stream, s.consume)
	}
	return readProviderEvents(ctx, stream, func(payload string) (bool, error) {
		var event struct {
			Type, Delta string
			Item        struct {
				Type string
			}
			Response struct {
				Status string
				Output []json.RawMessage
			}
		}
		if json.Unmarshal([]byte(payload), &event) != nil {
			return false, providerStreamError()
		}
		switch event.Type {
		case "error", "response.failed", "response.incomplete":
			return false, providerStreamError()
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_part.added":
			round.thinking()
		case "response.output_item.added":
			if event.Item.Type == "reasoning" {
				round.thinking()
			}
		case "response.output_text.delta":
			round.text(event.Delta)
		case "response.completed":
			return true, round.finish(Responses, event.Response.Status, event.Response.Output)
		}
		return false, nil
	})
}

type anthropicStream struct {
	round                           *nativeRound
	reason                          string
	blocks                          []json.RawMessage
	current                         map[string]any
	index                           int
	text, args, thinking, signature strings.Builder
}

func (s *anthropicStream) consume(payload string) (bool, error) {
	var event struct {
		Type  string
		Index int
		Block map[string]any `json:"content_block"`
		Delta struct {
			Type, Text, Thinking, Signature string
			Partial                         string          `json:"partial_json"`
			Reason                          string          `json:"stop_reason"`
			Citation                        json.RawMessage `json:"citation"`
		}
	}
	if json.Unmarshal([]byte(payload), &event) != nil {
		return false, providerStreamError()
	}
	d := event.Delta
	switch event.Type {
	case "error":
		return false, providerStreamError()
	case "content_block_start":
		if s.current != nil || event.Index != len(s.blocks) || event.Index >= 256 || event.Block == nil {
			return false, providerStreamError()
		}
		s.index, s.current = event.Index, event.Block
		if blockType, _ := s.current["type"].(string); blockType == "thinking" || blockType == "redacted_thinking" {
			s.round.thinking()
		}
		if initial, _ := s.current["text"].(string); initial != "" {
			s.round.text(initial)
			s.text.WriteString(initial)
		}
		if initial, _ := s.current["thinking"].(string); initial != "" {
			s.round.thinking()
			s.thinking.WriteString(initial)
		}
	case "content_block_delta":
		if s.current == nil || event.Index != s.index {
			return false, providerStreamError()
		}
		switch d.Type {
		case "text_delta":
			s.round.text(d.Text)
			s.text.WriteString(d.Text)
		case "input_json_delta":
			s.args.WriteString(d.Partial)
		case "thinking_delta":
			s.round.thinking()
			s.thinking.WriteString(d.Thinking)
		case "signature_delta":
			s.signature.WriteString(d.Signature)
		case "citations_delta":
			var list []any
			if existing, ok := s.current["citations"].([]any); ok {
				list = existing
			}
			s.current["citations"] = append(list, d.Citation)
		}
		if s.args.Len() > 1<<20 || s.text.Len()+s.thinking.Len()+s.signature.Len() > 8<<20 {
			return false, providerStreamError()
		}
	case "content_block_stop":
		if s.current == nil || event.Index != s.index {
			return false, providerStreamError()
		}
		if s.text.Len() > 0 {
			s.current["text"] = s.text.String()
		}
		if s.args.Len() > 0 {
			s.current["input"] = json.RawMessage(s.args.String())
		}
		if s.thinking.Len() > 0 {
			s.current["thinking"] = s.thinking.String()
		}
		if s.signature.Len() > 0 {
			s.current["signature"] = s.signature.String()
		}
		block, err := json.Marshal(s.current)
		if err != nil {
			return false, providerStreamError()
		}
		s.blocks = append(s.blocks, block)
		s.current = nil
		s.text.Reset()
		s.args.Reset()
		s.thinking.Reset()
		s.signature.Reset()
	case "message_delta":
		if d.Reason != "" {
			s.reason = d.Reason
		}
	case "message_stop":
		if s.current != nil {
			return false, providerStreamError()
		}
		return true, s.round.finish(AnthropicMessages, s.reason, s.blocks)
	}
	return false, nil
}
