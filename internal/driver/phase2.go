package driver

import (
	"context"
	"errors"
)

// InputRequest asks the person a question or offers them a browser takeover.
type InputRequest struct {
	BotID     string   `json:"bot_id,omitempty"`     // issuing bot, assigned by the harness
	MessageID string   `json:"message_id,omitempty"` // user message that initiated this work
	ID        string   `json:"id"`
	Kind      string   `json:"kind"` // question or takeover
	Question  string   `json:"question,omitempty"`
	Target    string   `json:"target,omitempty"` // workspace tab for human takeover
	Options   []string `json:"options,omitempty"`
}

// InputReply answers or dismisses one pending human request.
type InputReply struct {
	Outcome string `json:"outcome"` // answer or deny
	Answer  string `json:"answer,omitempty"`
}

type RequestInputFunc func(context.Context, InputRequest) (InputReply, error)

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
