// Package store keeps bots and their transcripts on disk, under the app's
// home directory (~/.bqbot, or $BQBOT_HOME).
package store

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"bqbot/internal/driver"
	"github.com/egoist/mygo"
)

// Bot is an agent the person chats with.
type Bot struct {
	Primary       bool   `json:"primary,omitempty"`
	Pinned        bool   `json:"pinned,omitempty"`
	Unread        bool   `json:"unread,omitempty"`
	Hidden        bool   `json:"hidden,omitempty"`
	Avatar        string `json:"avatar,omitempty"`
	Effort        string `json:"effort,omitempty"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Engine        string `json:"engine"`                   // driver name: claude, codex, pi, echo
	Model         string `json:"model,omitempty"`          // "" is the engine's default
	ModelProvider string `json:"model_provider,omitempty"` // Connection that supplied a bqbot model override.
	Persona       string `json:"persona,omitempty"`        // system prompt
	Cursor        string `json:"cursor,omitempty"`         // provider-native session to resume
	// Handoffs are the sessions in which the bot answers other bots, apart
	// from its conversation with the person: the asking bot's ID to the
	// session to resume.
	Handoffs map[string]string `json:"handoffs,omitempty"`
	Created  time.Time         `json:"created"`
}

// Message is one entry of a bot's transcript.
type Message struct {
	RequestID   string              `json:"request_id,omitempty"` // originating user message for a concurrent task
	BotID       string              `json:"bot_id,omitempty"`
	ToBotID     string              `json:"to_bot_id,omitempty"` // destination of a bot-to-bot handoff
	ThreadID    string              `json:"thread_id,omitempty"`
	ReplyTo     *MessageReference   `json:"reply_to,omitempty"`
	Attachments []driver.Attachment `json:"attachments,omitempty"`
	ID          string              `json:"id"`
	Role        string              `json:"role"` // user, assistant, error
	Text        string              `json:"text"`
	From        string              `json:"from,omitempty"` // in a handoff transcript, the user message's asking bot
	Tools       []string            `json:"tools,omitempty"`
	// ToolResults is keyed by position in Tools so old transcripts and
	// collaboration notes can keep their original ordered labels.
	ToolResults map[int]ToolResult `json:"tool_results,omitempty"`
	At          time.Time          `json:"at"`
}

// MessageReference identifies a quoted message in the same transcript. The
// service takes the excerpt and author from the original at send time.
type MessageReference struct {
	ID     string `json:"id"`
	BotID  string `json:"bot_id,omitempty"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
}

type ToolResult struct {
	Status driver.ToolStatus `json:"status"`
	Output string            `json:"output,omitempty"`
}

// Store is the app's data directory. Its methods are safe for concurrent use.
type Store struct {
	dir               string
	mu                sync.Mutex
	providerMu        sync.Mutex
	chatIndex         map[string]chatIndexFile // text-only, incrementally rebuilt from authoritative transcripts
	legacyProviderKey func(string) ([]byte, error)
}

// RemoteTLSDir holds the private credentials for the paired LAN gateway.
func (s *Store) RemoteTLSDir() string { return filepath.Join(s.dir, "remote-tls") }

// DefaultDir is $BQBOT_HOME, or ~/.bqbot.
func DefaultDir() (string, error) {
	if d := os.Getenv("BQBOT_HOME"); d != "" {
		return d, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".bqbot"), nil
}

// Open opens the store at dir, creating it.
func Open(dir string) (*Store, error) {
	for _, d := range []string{dir, filepath.Join(dir, "threads"), filepath.Join(dir, "work"), filepath.Join(dir, "handoffs")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir, legacyProviderKey: mygo.Secrets.Service("bqbot.model-providers").Get}, nil
}

func (s *Store) botsPath() string { return filepath.Join(s.dir, "bots.json") }

// Bots returns the bots in the order they were created.
func (s *Store) Bots() ([]Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bots, err := s.readBots()
	if err != nil {
		return nil, err
	}
	f, err := s.readProviders()
	if err != nil {
		return nil, err
	}
	for i := range bots {
		b := &bots[i]
		if b.Engine == "bqbot" && b.ModelProvider != f.Active {
			b.Model, b.Effort, b.ModelProvider = "", "", f.Active
		}
	}
	return bots, nil
}

func (s *Store) readBots() ([]Bot, error) {
	b, err := os.ReadFile(s.botsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var bots []Bot
	if err := json.Unmarshal(b, &bots); err != nil {
		return nil, fmt.Errorf("%s: %w", s.botsPath(), err)
	}
	return bots, nil
}

func (s *Store) writeBots(bots []Bot) error {
	return writeJSON(s.botsPath(), bots)
}

// MigrateBotProfiles drops retired tool modes from existing installations.
// Preserve fields written by other app versions when rewriting the file.
func (s *Store) MigrateBotProfiles() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var profiles []map[string]json.RawMessage
	if err := readJSONFile(s.botsPath(), &profiles); err != nil {
		return err
	}
	changed := false
	for _, profile := range profiles {
		if _, ok := profile["approval_mode"]; ok {
			delete(profile, "approval_mode")
			changed = true
		}
	}
	if changed {
		return writeJSON(s.botsPath(), profiles)
	}
	return nil
}

// EnsureDefaultAgent installs the starter once, including on upgrades. A
// renamed or deleted starter stays that way on subsequent launches.
func (s *Store) EnsureDefaultAgent() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	marker := filepath.Join(s.dir, "default-agent-v1.json")
	bots, err := s.readBots()
	if err != nil {
		return err
	}
	var starter string
	if err := readJSONFile(marker, &starter); err != nil {
		return err
	}
	if starter != "" {
		// Upgrade installations whose starter was created before primary Bots.
		// The marker stores its ID even if it has since been renamed or deleted.
		if assignDefaultPrimary(bots, starter) {
			return s.writeBots(bots)
		}
		return nil
	}
	id := "bqbot"
	for _, bot := range bots {
		if strings.EqualFold(bot.Name, "bqbot") {
			if assignDefaultPrimary(bots, bot.ID) {
				if err := s.writeBots(bots); err != nil {
					return err
				}
			}
			return writeJSON(marker, bot.ID)
		}
		if bot.ID == id {
			id = NewID()
		}
	}
	bot := Bot{ID: id, Name: "bqbot", Engine: "bqbot", Created: time.Now(), Persona: "你是 bqbot，用户的工作区助手。根据实际可用的工具协助用户，用工具结果核实操作是否成功。"}
	bots = append(bots, bot)
	assignDefaultPrimary(bots, bot.ID)
	if err := s.writeBots(bots); err != nil {
		return err
	}
	return writeJSON(marker, bot.ID)
}

func assignDefaultPrimary(bots []Bot, preferred string) bool {
	if len(bots) == 0 || slices.ContainsFunc(bots, func(b Bot) bool { return b.Primary }) {
		return false
	}
	index := slices.IndexFunc(bots, func(b Bot) bool { return b.ID == preferred })
	if index < 0 {
		index = slices.IndexFunc(bots, func(b Bot) bool { return !b.Hidden })
	}
	bots[max(index, 0)].Primary = true
	return true
}

// SetPrimaryBot replaces the main point of contact in one roster write.
func (s *Store) SetPrimaryBot(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	bots, err := s.readBots()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(bots, func(b Bot) bool { return b.ID == id }) {
		return errors.New("bot not found")
	}
	for i := range bots {
		bots[i].Primary = bots[i].ID == id
	}
	return s.writeBots(bots)
}

// SaveBot adds the bot, or replaces the one with its ID.
func (s *Store) SaveBot(bot Bot) error {
	if !validID(bot.ID) {
		return fmt.Errorf("invalid bot id %q", bot.ID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	bots, err := s.readBots()
	if err != nil {
		return err
	}
	for i := range bots {
		if bots[i].ID == bot.ID {
			bot.Primary = bots[i].Primary
			if !sameSession(bots[i], bot) {
				if err := s.invalidateThreadCursorsLocked(bot); err != nil {
					return err
				}
				bot.Cursor = ""
				bot.Handoffs = nil
			}
			bots[i] = bot
			return s.writeBots(bots)
		}
	}
	bot.Primary = false
	return s.writeBots(append(bots, bot))
}

// DeleteBot removes the bot, its transcript, its handoff transcripts (both
// ways) and its working directory.
func (s *Store) DeleteBot(id string) error {
	if !validID(id) {
		return fmt.Errorf("invalid bot id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	bots, err := s.readBots()
	if err != nil {
		return err
	}
	kept := bots[:0]
	removedPrimary := false
	for _, b := range bots {
		if b.ID != id {
			delete(b.Handoffs, id) // its session with the deleted bot
			kept = append(kept, b)
		} else {
			removedPrimary = b.Primary
		}
	}
	if removedPrimary {
		assignDefaultPrimary(kept, "")
	}
	if err := s.writeBots(kept); err != nil {
		return err
	}
	if err := os.Remove(s.threadPath(id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(filepath.Join(s.dir, "handoffs", id)); err != nil {
		return err
	}
	for _, b := range kept {
		if err := os.Remove(s.handoffPath(b.ID, id)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := s.deleteEvents(id, kept); err != nil {
		return err
	}
	if err := s.deleteChatDataLocked(id); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(s.dir, "work", id))
}

// WorkDir returns the bot's own working directory, creating it.
func (s *Store) WorkDir(id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("invalid bot id %q", id)
	}
	d := filepath.Join(s.dir, "work", id)
	return d, os.MkdirAll(d, 0o700)
}

func (s *Store) threadPath(id string) string {
	return filepath.Join(s.dir, "threads", id+".ndjson")
}

func (s *Store) handoffPath(botID, askerID string) string {
	return filepath.Join(s.dir, "handoffs", botID, askerID+".ndjson")
}

// Append adds a message to the bot's transcript.
func (s *Store) Append(botID string, m Message) error {
	if !validID(botID) {
		return fmt.Errorf("invalid bot id %q", botID)
	}
	return s.appendTo(s.threadPath(botID), m)
}

// AppendHandoff adds a message to the transcript of the bot's session with
// the asking bot.
func (s *Store) AppendHandoff(botID, askerID string, m Message) error {
	if !validID(botID) || !validID(askerID) {
		return fmt.Errorf("invalid bot id %q or %q", botID, askerID)
	}
	return s.appendTo(s.handoffPath(botID, askerID), m)
}

func (s *Store) appendTo(path string, m any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendLocked(path, m)
}

func (s *Store) appendLocked(path string, m any) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Transcript returns the bot's messages, oldest first. A line that does not
// parse, as one cut short by a crash, is skipped.
func (s *Store) Transcript(botID string) ([]Message, error) {
	if !validID(botID) {
		return nil, fmt.Errorf("invalid bot id %q", botID)
	}
	return s.read(s.threadPath(botID))
}

// HandoffTranscript returns the messages of the bot's session with the
// asking bot, oldest first.
func (s *Store) HandoffTranscript(botID, askerID string) ([]Message, error) {
	if !validID(botID) || !validID(askerID) {
		return nil, fmt.Errorf("invalid bot id %q or %q", botID, askerID)
	}
	return s.read(s.handoffPath(botID, askerID))
}

func (s *Store) read(path string) ([]Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readMessages(path)
}

func readMessages(path string) ([]Message, error) {
	rows, err := decodeMessages(path, false)
	return slices.DeleteFunc(rows, func(m Message) bool {
		return legacyHandoffNotice(m.Role, m.From, m.BotID, m.ToBotID, m.Text)
	}), err
}

var oldHandoffCompletion = regexp.MustCompile(`^ \(assignment [0-9a-f]{16}, thread [a-z0-9-]{1,64}\)\. Continue answering the original request using this result\. If the acceptance criterion is not met, coordinate_bots with mode rework can request a correction\.\n\n`)
var oldHandoffFailure = regexp.MustCompile(`^ failed \(assignment [0-9a-f]{16}\)\. Explain the failure and continue\.\n`)

// Older releases stored internal continuation prompts as bot-to-bot messages.
// Match their sender metadata and exact wire format so human quotes survive.
func legacyHandoffNotice(role, from, botID, toBotID, text string) bool {
	if role != "user" || from == "" || botID == "" || toBotID == "" || botID == toBotID {
		return false
	}
	if detail, ok := strings.CutPrefix(text, "Handoff completed by "+from); ok {
		return oldHandoffCompletion.MatchString(detail)
	}
	detail, ok := strings.CutPrefix(text, "Handoff to "+from)
	return ok && oldHandoffFailure.MatchString(detail)
}

func decodeMessages(path string, strict bool) ([]Message, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var msgs []Message
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 32<<20)
	for sc.Scan() {
		var m Message
		if err := json.Unmarshal(sc.Bytes(), &m); err == nil {
			msgs = append(msgs, m)
		} else if strict {
			return nil, fmt.Errorf("read transcript %s at message %d: %w", filepath.Base(path), len(msgs)+1, err)
		}
	}
	return msgs, sc.Err()
}

// NewID returns a random ID.
func NewID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// validID keeps IDs to what NewID makes, so they are safe in file paths.
func validID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r == '-') {
			return false
		}
	}
	return true
}
