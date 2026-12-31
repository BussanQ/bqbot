package driver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"strings"
)

// OpenAI is a stateless OpenAI-compatible chat completions streaming driver.
// Each turn replays history using the selected provider connection.
type OpenAI struct{ Client *http.Client }

// API is the OpenAI-compatible driver.
type API = OpenAI

func (*OpenAI) Name() string   { return "openai" }
func (*OpenAI) Binary() string { return "" }

func imageDataURL(a Attachment) (string, error) {
	switch a.MIME {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", fmt.Errorf("unsupported image MIME type %q", a.MIME)
	}
	if a.Data == "" {
		return "", fmt.Errorf("empty image attachment")
	}
	if _, err := base64.StdEncoding.DecodeString(a.Data); err != nil {
		return "", fmt.Errorf("invalid base64 image: %w", err)
	}
	return "data:" + a.MIME + ";base64," + a.Data, nil
}

type providerMessage struct {
	Role      string        `json:"role"`
	Content   any           `json:"content"`
	ToolCalls []apiToolCall `json:"tool_calls,omitempty"`
	ToolID    string        `json:"tool_call_id,omitempty"`
	// Responses reasoning items and Anthropic signed thinking belong to this turn only.
	Native []json.RawMessage `json:"-"`
}

type imagePart struct {
	Type  string            `json:"type"`
	Text  string            `json:"text,omitempty"`
	Image *providerImageURL `json:"image_url,omitempty"`
}

type providerImageURL struct {
	URL string `json:"url"`
}

type functionTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

func apiMessage(role, text string, images []Attachment) (providerMessage, error) {
	m := providerMessage{Role: role, Content: text}
	if len(images) == 0 {
		return m, nil
	}
	var content []imagePart
	if text != "" {
		content = append(content, imagePart{Type: "text", Text: text})
	}
	for _, a := range images {
		url, err := imageDataURL(a)
		if err != nil {
			return m, err
		}
		part := imagePart{Type: "image_url", Image: &providerImageURL{URL: url}}
		content = append(content, part)
	}
	m.Content = content
	return m, nil
}

func apiHistory(in TurnInput) ([]providerMessage, error) {
	messages := make([]providerMessage, 0, len(in.History)+2)
	if in.System != "" {
		messages = append(messages, providerMessage{Role: "system", Content: in.System})
	}
	for _, h := range in.History {
		if h.Role != "user" && h.Role != "assistant" {
			continue
		}
		role, content := h.Role, h.Text
		if role == "assistant" && len(h.Attachments) > 0 {
			messages = append(messages, providerMessage{Role: role, Content: content})
			role, content = "user", "Images returned by tools during the preceding assistant reply:"
		}
		m, err := apiMessage(role, content, h.Attachments)
		if err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	m, err := apiMessage("user", in.Text, in.Attachments)
	if err != nil {
		return nil, err
	}
	return append(messages, m), nil
}

func (d *OpenAI) Run(ctx context.Context, in TurnInput, emit func(Event)) error {
	messages, err := apiHistory(in)
	if err != nil {
		return err
	}
	return d.round(ctx, in, messages, nil, nil, emit)
}

func (d *OpenAI) round(ctx context.Context, in TurnInput, messages []providerMessage, tools []functionTool, calls *apiToolRound, emit func(Event)) error {
	cfg := in.Settings
	u, err := providerEndpoint(cfg, false)
	if err != nil {
		return err
	}
	model := in.Model
	if model == "" {
		model = "gpt-4.1"
		if catalog := Catalog("api", cfg); len(catalog) > 0 {
			model = catalog[0].ID
		}
	}
	body := providerBody(cfg.Protocol, model, in.Effort, messages, tools)
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if err := setProviderAuth(req, cfg, calls == nil); err != nil {
		return err
	}
	client := d.Client
	if client == nil {
		client = http.DefaultClient
	}
	if cfg.Protocol != "" || (calls != nil && d.Client == nil) {
		local := *client
		local.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &local
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("API request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Do not echo provider bodies, which can contain credentials or request contents.
		return fmt.Errorf("%w: API HTTP %d", ErrTurnFailed, resp.StatusCode)
	}
	if cfg.Protocol == Responses || cfg.Protocol == AnthropicMessages {
		return readNativeRound(ctx, resp.Body, cfg.Protocol, calls, len(tools) > 0, emit)
	}
	return readChatRound(ctx, resp.Body, calls, len(tools) > 0, emit)
}

func readChatRound(ctx context.Context, stream io.Reader, calls *apiToolRound, hasTools bool, emit func(Event)) error {
	finished := false
	inThinking := false
	hasNonEmptyRaw := func(raw json.RawMessage) bool {
		s := strings.TrimSpace(string(raw))
		return s != "" && s != "null" && s != `""` && s != "{}" && s != "[]"
	}
	consume := func(payload string) error {
		if payload == "[DONE]" {
			if calls != nil && len(calls.Calls) != 0 && !calls.Complete {
				return fmt.Errorf("%w: incomplete tool call", ErrTurnFailed)
			}
			finished = true
			return nil
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Delta struct {
					Content          string          `json:"content"`
					ReasoningContent json.RawMessage `json:"reasoning_content"`
					Reasoning        json.RawMessage `json:"reasoning"`
					ToolCalls        json.RawMessage `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return fmt.Errorf("%w: invalid API stream JSON", ErrTurnFailed)
		}
		if len(chunk.Error) != 0 && string(chunk.Error) != "null" {
			return fmt.Errorf("%w: API stream error", ErrTurnFailed)
		}
		if len(chunk.Choices) == 0 {
			return nil
		}
		c := chunk.Choices[0]
		if len(c.Delta.ToolCalls) != 0 && string(c.Delta.ToolCalls) != "null" && string(c.Delta.ToolCalls) != "[]" {
			if calls == nil || !hasTools {
				return fmt.Errorf("%w: API tool calls are unsupported", ErrTurnFailed)
			}
			inThinking = false
			if err := calls.add(c.Delta.ToolCalls); err != nil {
				return err
			}
		}
		if (hasNonEmptyRaw(c.Delta.ReasoningContent) || hasNonEmptyRaw(c.Delta.Reasoning)) && c.Delta.Content == "" {
			if !inThinking {
				inThinking = true
				emit(Event{Kind: EvThinking})
			}
		}
		if c.Delta.Content != "" {
			inThinking = false
			emit(Event{Kind: EvText, Text: c.Delta.Content})
		}
		if c.FinishReason != nil && *c.FinishReason != "" {
			if calls != nil && *c.FinishReason == "tool_calls" && len(calls.Calls) > 0 {
				calls.Complete = true
			} else if *c.FinishReason != "stop" || (calls != nil && len(calls.Calls) > 0) {
				return fmt.Errorf("%w: unexpected API finish reason", ErrTurnFailed)
			}
			finished = true
		}
		return nil
	}
	return readProviderEvents(ctx, stream, func(payload string) (bool, error) { err := consume(payload); return finished, err })
}

func readProviderEvents(ctx context.Context, stream io.Reader, consume func(string) (bool, error)) error {
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 16<<10), 16<<20)
	var data []string
	size := 0
	flush := func() (bool, error) {
		if len(data) == 0 {
			return false, nil
		}
		done, err := consume(strings.Join(data, "\n"))
		data = nil
		size = 0
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return done, err
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			done, err := flush()
			if err != nil || done {
				return err
			}
		} else if value, ok := strings.CutPrefix(line, "data:"); ok {
			size += len(value) + 1
			if size > 16<<20 {
				return fmt.Errorf("%w: API event too large", ErrTurnFailed)
			}
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanner.Err() != nil {
		return fmt.Errorf("%w: API stream interrupted", ErrTurnFailed)
	}
	done, err := flush()
	if err != nil || done {
		return err
	}
	return fmt.Errorf("%w: API stream ended before completion", ErrTurnFailed)
}
