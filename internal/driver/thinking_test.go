package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDriversEmitDeduplicatedThinkingEvents(t *testing.T) {
	t.Run("AnthropicMessages", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, ev := range []string{
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 1"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"step 2"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"answer"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
				`{"type":"message_stop"}`,
			} {
				providerEvent(w, ev)
			}
		}))
		defer s.Close()
		events, err := collect(t, &Builtin{}, TurnInput{
			Text:     "hi",
			Settings: EngineSettings{Protocol: AnthropicMessages, BaseURL: s.URL + "/v1", ProviderKey: "k", Models: []string{"m"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var thinkingCount int
		for _, e := range events {
			if e.Kind == EvThinking {
				thinkingCount++
			}
		}
		if thinkingCount != 1 || text(events) != "answer" {
			t.Fatalf("events=%+v", events)
		}
	})

	t.Run("OpenAIResponses", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, ev := range []string{
				`{"type":"response.output_item.added","item":{"type":"reasoning"}}`,
				`{"type":"response.reasoning_summary_text.delta","delta":"analyzing"}`,
				`{"type":"response.output_text.delta","delta":"ok"}`,
				`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}}`,
			} {
				providerEvent(w, ev)
			}
		}))
		defer s.Close()
		events, err := collect(t, &Builtin{}, TurnInput{
			Text:     "hi",
			Settings: EngineSettings{Protocol: Responses, BaseURL: s.URL + "/v1", ProviderKey: "k", Models: []string{"m"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var thinkingCount int
		for _, e := range events {
			if e.Kind == EvThinking {
				thinkingCount++
			}
		}
		if thinkingCount != 1 || text(events) != "ok" {
			t.Fatalf("events=%+v", events)
		}
	})

	t.Run("ChatCompletions", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, ev := range []string{
				`{"choices":[{"delta":{"reasoning_content":"hmm"}}]}`,
				`{"choices":[{"delta":{"reasoning":{"summary":"still thinking"}}}]}`,
				`{"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", ev)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		}))
		defer s.Close()
		events, err := collect(t, &Builtin{}, TurnInput{
			Text:     "hi",
			Settings: EngineSettings{Protocol: ChatCompletions, BaseURL: s.URL, Models: []string{"m"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var thinkingCount int
		for _, e := range events {
			if e.Kind == EvThinking {
				thinkingCount++
			}
		}
		if thinkingCount != 1 || text(events) != "done" {
			t.Fatalf("events=%+v", events)
		}
	})

	t.Run("ClaudeAndPiAndGrok", func(t *testing.T) {
		var claudeEvents []Event
		cp := &claudeParser{emit: func(e Event) { claudeEvents = append(claudeEvents, e) }}
		for _, line := range []string{
			`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"thinking"}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","text":"..."}}}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}}`,
		} {
			if err := cp.line([]byte(line)); err != nil {
				t.Fatal(err)
			}
		}
		if len(claudeEvents) != 2 || claudeEvents[0].Kind != EvThinking || claudeEvents[1].Kind != EvText {
			t.Fatalf("claudeEvents=%+v", claudeEvents)
		}

		var piEvents []Event
		pp := &piParser{emit: func(e Event) { piEvents = append(piEvents, e) }}
		for _, line := range []string{
			`{"type":"message_update","assistantMessageEvent":{"type":"thinking_start"}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","delta":"..."}}`,
			`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"ok"}}`,
		} {
			if err := pp.line([]byte(line)); err != nil {
				t.Fatal(err)
			}
		}
		if len(piEvents) != 2 || piEvents[0].Kind != EvThinking || piEvents[1].Kind != EvText {
			t.Fatalf("piEvents=%+v", piEvents)
		}

		var grokEvents []Event
		conn := &acpConnection{ctx: context.Background(), stream: true, sessionID: "s", emit: func(e Event) { grokEvents = append(grokEvents, e) }}
		for _, raw := range []string{
			`{"sessionId":"s","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"..."}}}`,
			`{"sessionId":"s","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"..."}}}`,
			`{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}}`,
		} {
			if err := conn.incoming(acpMessage{Method: "session/update", Params: json.RawMessage(raw)}); err != nil {
				t.Fatal(err)
			}
		}
		if len(grokEvents) != 2 || grokEvents[0].Kind != EvThinking || grokEvents[1].Kind != EvText {
			t.Fatalf("grokEvents=%+v", grokEvents)
		}
	})
}
