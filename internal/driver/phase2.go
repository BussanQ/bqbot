package driver

import (
	"context"
	"encoding/json"
	"errors"
)

// ApprovalRequest asks the person to authorize a tool or answer a question.
type ApprovalRequest struct {
	BotID     string          `json:"bot_id,omitempty"`     // issuing bot, assigned by the harness
	MessageID string          `json:"message_id,omitempty"` // user message that initiated this work
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // tool, question or takeover
	Tool      string          `json:"tool,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Question  string          `json:"question,omitempty"`
	Target    string          `json:"target,omitempty"` // workspace tab for human takeover
	Options   []string        `json:"options,omitempty"`
}

// ApprovalDecision is a single-use answer to an approval request.
type ApprovalDecision struct {
	Outcome string `json:"outcome"` // allow, deny, answer
	Answer  string `json:"answer,omitempty"`
}

type ApproveFunc func(context.Context, ApprovalRequest) (ApprovalDecision, error)

// Attachment stores validated image or opaque file bytes as base64.
type Attachment struct {
	Name string `json:"name"`
	MIME string `json:"mime"`
	Data string `json:"data"`
}

// HistoryMessage is replayed when the provider has lost a session.
type HistoryMessage struct {
	Role        string       `json:"role"`
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Model is an entry in an engine's model catalog.
type Model struct {
	DefaultEffort string   `json:"default_effort,omitempty"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Engine        string   `json:"engine"`
	Efforts       []string `json:"efforts,omitempty"`
}

// EngineSettings configure an engine without putting credentials in UI responses.
type EngineSettings struct {
	// These fields are resolved for one local request and never serialized.
	Protocol    string   `json:"-"`
	ProviderID  string   `json:"-"`
	ProviderKey string   `json:"-"`
	Path        string   `json:"path,omitempty"`
	BaseURL     string   `json:"base_url,omitempty"`
	APIKeyEnv   string   `json:"api_key_env,omitempty"`
	Models      []string `json:"models,omitempty"`
}

// ErrSessionExpired means a provider rejected its continuation before producing output.
var ErrSessionExpired = errors.New("session expired")
