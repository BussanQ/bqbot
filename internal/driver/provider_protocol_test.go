package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func providerEvent(w http.ResponseWriter, s string) { fmt.Fprintf(w, "data: %s\n\n", s) }

func TestProviderNativeToolRounds(t *testing.T) {
	for _, protocol := range []string{Responses, AnthropicMessages} {
		t.Run(protocol, func(t *testing.T) {
			rounds := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := "/v1/responses"
				if protocol == AnthropicMessages {
					path = "/v1/messages"
					if r.Header.Get("x-api-key") != "test-token" || r.Header.Get("anthropic-version") == "" || r.Header.Get("Authorization") != "" {
						t.Error("Anthropic authentication")
					}
				} else if r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("Responses authentication")
				}
				if r.Method == "GET" {
					if r.URL.Path != "/v1/models" {
						t.Error("model discovery path")
					}
					fmt.Fprint(w, `{"data":[{"id":"fixture","display_name":"Fixture"}]}`)
					return
				}
				if r.URL.Path != path {
					t.Errorf("request path %s", r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if body["model"] != "fixture" || body["stream"] != true || body["tools"] == nil {
					t.Error("model configuration")
				}
				data, _ := json.Marshal(body)
				wire := string(data)
				rounds++
				w.Header().Set("Content-Type", "text/event-stream")
				if rounds == 1 && (!strings.Contains(wire, "image") || !strings.Contains(wire, "aGk=")) {
					t.Error("image missing")
				}
				if protocol == Responses {
					if rounds == 1 {
						providerEvent(w, `{"type":"response.completed","response":{"status":"completed","output":[{"type":"reasoning","id":"r1","encrypted_content":"signed-round"},{"type":"function_call","call_id":"call_a","name":"ask_user","arguments":"{\"question\":\"哪一项？\"}"}]}}`)
					} else {
						if !strings.Contains(wire, "signed-round") || !strings.Contains(wire, "function_call_output") || !strings.Contains(wire, "第二项") {
							t.Error("lost responses round")
						}
						providerEvent(w, `{"type":"response.output_text.delta","delta":"完成"}`)
						providerEvent(w, `{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"完成"}]}]}}`)
					}
				} else {
					if rounds == 1 {
						for _, ev := range []string{
							`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
							`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"signed-round"}}`,
							`{"type":"content_block_stop","index":0}`,
							`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_a","name":"ask_user","input":{}}}`,
							`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"question\":\"哪一项？\"}"}}`,
							`{"type":"content_block_stop","index":1}`,
							`{"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
						} {
							providerEvent(w, ev)
						}
					} else {
						if !strings.Contains(wire, "signed-round") || !strings.Contains(wire, "tool_result") || !strings.Contains(wire, "第二项") {
							t.Error("lost Anthropic round")
						}
						for _, ev := range []string{`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`, `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"完成"}}`, `{"type":"content_block_stop","index":0}`, `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`} {
							providerEvent(w, ev)
						}
					}
					providerEvent(w, `{"type":"message_stop"}`)
				}
			}))
			defer server.Close()
			cfg := EngineSettings{BaseURL: server.URL + "/v1", ProviderKey: "test-token", Protocol: protocol, Models: []string{"fixture"}}
			list, err := DiscoverModels(context.Background(), &Builtin{}, cfg)
			if err != nil || list.Default != "fixture" || list.Source != "agent" {
				t.Fatal(list, err)
			}
			events, err := collect(t, &Builtin{}, TurnInput{Text: "看图", System: "简洁", Attachments: []Attachment{{MIME: "image/png", Data: "aGk="}}, Settings: cfg, CanAskUser: true, Approve: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
				return ApprovalDecision{Outcome: "answer", Answer: "第二项"}, nil
			}})
			if err != nil || text(events) != "完成" || rounds != 2 {
				t.Fatalf("rounds=%d text=%q err=%v", rounds, text(events), err)
			}
		})
	}
}

func TestProviderAnonymousChatIgnoresAmbientKey(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "different-provider")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("ambient credential attached to explicit anonymous profile")
		}
		providerEvent(w, `{"choices":[{"delta":{"content":"OK"},"finish_reason":"stop"}]}`)
	}))
	defer s.Close()
	events, err := collect(t, &Builtin{}, TurnInput{Text: "hi", Settings: EngineSettings{Protocol: ChatCompletions, BaseURL: s.URL, Models: []string{"local"}}})
	if err != nil || text(events) != "OK" {
		t.Fatal(err)
	}
}

func TestProviderRejectsIncompleteNativeStream(t *testing.T) {
	for _, p := range []string{Responses, AnthropicMessages} {
		var calls apiToolRound
		err := readNativeRound(context.Background(), strings.NewReader("data: {\"type\":\"error\",\"message\":\"private-body\"}\n\n"), p, &calls, true, func(Event) {})
		if err == nil || strings.Contains(err.Error(), "private-body") || calls.Complete {
			t.Fatal("invalid response accepted", p)
		}
	}
}
