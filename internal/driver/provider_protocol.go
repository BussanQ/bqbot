package driver

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	ChatCompletions   = "chat-completions"
	Responses         = "responses"
	AnthropicMessages = "anthropic-messages"
)

func providerEndpoint(cfg EngineSettings, models bool) (*url.URL, error) {
	base := cfg.BaseURL
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid API base URL")
	}
	path := strings.TrimRight(u.Path, "/")
	suffix := "/chat/completions"
	switch cfg.Protocol {
	case "", ChatCompletions:
	case Responses:
		suffix = "/responses"
	case AnthropicMessages:
		path = strings.TrimSuffix(strings.TrimSuffix(path, "/v1/messages"), "/v1") + "/v1"
		suffix = "/messages"
	default:
		return nil, errors.New("unknown model service protocol")
	}
	path = strings.TrimSuffix(path, suffix)
	if models {
		suffix = "/models"
	}
	u.Path = path + suffix
	u.RawPath = ""
	return u, nil
}

func setProviderAuth(req *http.Request, cfg EngineSettings, legacyOpenAI bool) error {
	key := cfg.ProviderKey
	if cfg.Protocol == "" {
		env := cfg.APIKeyEnv
		if env == "" && (legacyOpenAI || (req.URL.Scheme == "https" && strings.EqualFold(req.URL.Host, "api.openai.com"))) {
			env = "OPENAI_API_KEY"
		}
		key = os.Getenv(env)
		if cfg.APIKeyEnv != "" && key == "" {
			return fmt.Errorf("API key environment variable %s is empty", env)
		}
	}
	if cfg.Protocol == AnthropicMessages {
		req.Header.Set("anthropic-version", "2023-06-01")
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
	} else if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	return nil
}

type wireObject = map[string]any

func providerBody(protocol, model, effort string, messages []providerMessage, tools []functionTool) wireObject {
	body := wireObject{"model": model, "stream": true}
	if protocol != Responses && protocol != AnthropicMessages {
		body["messages"] = messages
		if len(tools) > 0 {
			body["tools"] = tools
		}
		if effort != "" {
			body["reasoning_effort"] = effort
		}
		return body
	}
	var input []any
	var anthropicUser []any
	flushUser := func() {
		if len(anthropicUser) > 0 {
			input = append(input, wireObject{"role": "user", "content": anthropicUser})
			anthropicUser = nil
		}
	}
	for _, m := range messages {
		if protocol == AnthropicMessages {
			if m.Role == "system" {
				body["system"] = m.Content
				continue
			}
			if m.Role == "tool" {
				anthropicUser = append(anthropicUser, wireObject{"type": "tool_result", "tool_use_id": m.ToolID, "content": m.Content})
				continue
			}
			if m.Role == "user" {
				anthropicUser = append(anthropicUser, providerParts(m.Content, true)...)
				continue
			}
			flushUser()
			if len(m.Native) > 0 {
				input = append(input, wireObject{"role": "assistant", "content": m.Native})
			} else {
				input = append(input, wireObject{"role": m.Role, "content": m.Content})
			}
		} else {
			if len(m.Native) > 0 {
				for _, item := range m.Native {
					input = append(input, item)
				}
				continue
			}
			if m.Role == "tool" {
				input = append(input, wireObject{"type": "function_call_output", "call_id": m.ToolID, "output": m.Content})
				continue
			}
			content := m.Content
			if _, ok := content.([]imagePart); ok {
				content = providerParts(content, false)
			}
			input = append(input, wireObject{"role": m.Role, "content": content})
		}
	}
	flushUser()
	if protocol == Responses {
		body["input"] = input
		body["store"] = false
		body["include"] = []string{"reasoning.encrypted_content"}
		if effort != "" {
			body["reasoning"] = wireObject{"effort": effort}
		}
	} else {
		body["messages"] = input
		body["max_tokens"] = 4096
	}
	var defs []wireObject
	for _, tool := range tools {
		f := tool.Function
		entry := wireObject{"name": f.Name, "description": f.Description}
		if protocol == AnthropicMessages {
			entry["input_schema"] = f.Parameters
		} else {
			entry["type"] = "function"
			entry["parameters"] = f.Parameters
			entry["strict"] = false
		}
		defs = append(defs, entry)
	}
	if len(defs) > 0 {
		body["tools"] = defs
	}
	return body
}

func providerParts(content any, anthropic bool) []any {
	if text, ok := content.(string); ok {
		return []any{wireObject{"type": "text", "text": text}}
	}
	parts, _ := content.([]imagePart)
	var out []any
	for _, p := range parts {
		if p.Image == nil {
			kind := "input_text"
			if anthropic {
				kind = "text"
			}
			out = append(out, wireObject{"type": kind, "text": p.Text})
		} else if anthropic {
			mime, data, _ := strings.Cut(strings.TrimPrefix(p.Image.URL, "data:"), ";base64,")
			out = append(out, wireObject{"type": "image", "source": wireObject{"type": "base64", "media_type": mime, "data": data}})
		} else {
			out = append(out, wireObject{"type": "input_image", "image_url": p.Image.URL})
		}
	}
	return out
}
