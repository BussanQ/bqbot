package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"bqbot/internal/driver"
)

// ProviderProfile contains only information that can be returned to the WebView.
type ProviderProfile struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Preset   string `json:"preset"`
	Protocol string `json:"protocol"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	HasKey   bool   `json:"has_key,omitempty"`
}

type ProviderState struct {
	Active      string            `json:"active"`
	Profiles    []ProviderProfile `json:"profiles"`
	Environment bool              `json:"environment,omitempty"`
}

// ProviderChange.APIKey is write-only. Nil keeps the credential, an empty value clears it.
type ProviderChange struct {
	Action   string  `json:"action"`
	ID       string  `json:"id,omitempty"`
	Name     string  `json:"name,omitempty"`
	Preset   string  `json:"preset,omitempty"`
	Protocol string  `json:"protocol,omitempty"`
	BaseURL  string  `json:"base_url,omitempty"`
	Model    string  `json:"model,omitempty"`
	APIKey   *string `json:"api_key,omitempty"`
}

type savedProvider struct {
	ProviderProfile
	LegacyVault string `json:"vault,omitempty"`
	Sealed      []byte `json:"sealed,omitempty"`
}

type providerFile struct {
	Active      string          `json:"active,omitempty"`
	LegacyVault string          `json:"vault,omitempty"`
	Profiles    []savedProvider `json:"profiles"`
}

var ErrProviderInput = errors.New("模型连接配置无效")

func providerInput(msg string) error { return fmt.Errorf("%w：%s", ErrProviderInput, msg) }

func (s *Store) readProviders() (providerFile, error) {
	var f providerFile
	b, err := os.ReadFile(filepath.Join(s.dir, "providers.json"))
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err = json.Unmarshal(b, &f); err != nil {
		return f, errors.New("无法读取模型连接配置")
	}
	if f.Active != "" && f.index(f.Active) < 0 {
		return f, errors.New("当前模型连接已损坏")
	}
	// A legacy file can name a shared vault. Materialize that reference on
	// each old credential before mixing it with locally encrypted profiles.
	if f.LegacyVault != "" {
		for i := range f.Profiles {
			p := &f.Profiles[i]
			if p.LegacyVault == "" && len(p.Sealed) > 0 {
				p.LegacyVault = f.LegacyVault
			}
		}
		f.LegacyVault = ""
	}
	return f, nil
}

func (s *Store) writeProviders(f providerFile) error {
	return writeJSON(filepath.Join(s.dir, "providers.json"), f)
}

func (f providerFile) index(id string) int {
	return slices.IndexFunc(f.Profiles, func(p savedProvider) bool { return p.ID == id })
}

func (f providerFile) public() ProviderState {
	state := ProviderState{Active: f.Active, Profiles: make([]ProviderProfile, 0, len(f.Profiles)), Environment: os.Getenv("OPENAI_API_KEY") != ""}
	for _, p := range f.Profiles {
		profile := p.ProviderProfile
		profile.HasKey = len(p.Sealed) != 0
		state.Profiles = append(state.Profiles, profile)
	}
	return state
}

// Providers lists connection metadata without reading any credentials.
func (s *Store) Providers() (ProviderState, error) {
	f, err := s.readProviders()
	return f.public(), err
}

func validProviderText(text string, max int) bool {
	return text != "" && len(text) <= max && strings.IndexFunc(text, unicode.IsControl) == -1
}

func (p ProviderProfile) binding() []byte {
	return []byte(strings.Join([]string{p.ID, p.Preset, p.Protocol, p.BaseURL}, "\x00"))
}

func (p ProviderProfile) validate() error {
	if !validProviderText(p.Name, 160) || !validProviderText(p.Model, 256) || !validID(p.Preset) {
		return providerInput("请填写连接名称、提供商和模型 ID")
	}
	switch p.Protocol {
	case driver.ChatCompletions, driver.Responses, driver.AnthropicMessages:
	default:
		return providerInput("请选择支持的 API 协议")
	}
	u, err := url.Parse(p.BaseURL)
	if err != nil || !validProviderText(p.BaseURL, 4096) || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(p.BaseURL, "#") {
		return providerInput("请输入 HTTP(S) 基础地址，凭据请填入 API 密钥栏")
	}
	return nil
}

// UpdateProvider publishes the metadata and sealed key together.
func (s *Store) UpdateProvider(v ProviderChange) (ProviderState, error) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	f, err := s.readProviders()
	if err != nil {
		return ProviderState{}, err
	}
	i := f.index(v.ID)
	if v.ID != "" && i < 0 {
		return ProviderState{}, providerInput("连接已不存在，请重新打开设置")
	}
	switch v.Action {
	case "activate":
		f.Active = v.ID
	case "remove":
		if i < 0 {
			return ProviderState{}, providerInput("请选择要移除的连接")
		}
		f.Profiles = slices.Delete(f.Profiles, i, i+1)
		if f.Active == v.ID {
			f.Active = ""
		}
	case "save":
		p := savedProvider{ProviderProfile: ProviderProfile{ID: v.ID, Name: strings.TrimSpace(v.Name), Preset: v.Preset, Protocol: v.Protocol, BaseURL: strings.TrimRight(strings.TrimSpace(v.BaseURL), "/"), Model: strings.TrimSpace(v.Model)}}
		if err := p.validate(); err != nil {
			return ProviderState{}, err
		}
		if i < 0 {
			if len(f.Profiles) >= 100 {
				return ProviderState{}, providerInput("最多可保存 100 个连接")
			}
			p.ID = NewID()
		} else if v.APIKey == nil {
			old := f.Profiles[i]
			if len(old.Sealed) > 0 && (p.BaseURL != old.BaseURL || p.Preset != old.Preset || p.Protocol != old.Protocol) {
				return ProviderState{}, providerInput("接口已变更，请重新输入密钥或明确选择免密连接")
			}
			p.Sealed, p.LegacyVault = old.Sealed, old.LegacyVault
		}
		if v.APIKey != nil && *v.APIKey != "" {
			key := *v.APIKey
			if len(key) > 8192 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) != -1 {
				return ProviderState{}, providerInput("API 密钥应为不含空格和换行的可见字符")
			}
			if err := s.sealProviderKey(f, &p, []byte(key)); err != nil {
				return ProviderState{}, err
			}
		}
		if i < 0 {
			f.Profiles = append(f.Profiles, p)
		} else {
			f.Profiles[i] = p
		}
		f.Active = p.ID
	default:
		return ProviderState{}, providerInput("未知的连接操作")
	}
	if f.Active != "" && v.Action != "remove" {
		p := &f.Profiles[f.index(f.Active)]
		if p.LegacyVault != "" && len(p.Sealed) > 0 {
			key, err := s.unlockProviderKey(f, p)
			clear(key)
			if err != nil {
				return ProviderState{}, err
			}
		}
	}
	if err = s.writeProviders(f); err != nil {
		return ProviderState{}, err
	}
	return f.public(), nil
}

// BuiltinProvider takes one snapshot of the active endpoint, model and credential.
// Public catalog and validation paths can request metadata without reading a key.
func (s *Store) BuiltinProvider(legacy driver.EngineSettings, withKey bool) (driver.EngineSettings, error) {
	if withKey {
		s.providerMu.Lock()
		defer s.providerMu.Unlock()
	}
	f, err := s.readProviders()
	if err != nil || f.Active == "" {
		return legacy, err
	}
	p := &f.Profiles[f.index(f.Active)]
	if err := p.validate(); err != nil {
		return driver.EngineSettings{}, err
	}
	cfg := driver.EngineSettings{BaseURL: p.BaseURL, Protocol: p.Protocol, Models: []string{p.Model}, ProviderID: p.ID}
	if withKey && len(p.Sealed) > 0 {
		migrating := p.LegacyVault != ""
		key, err := s.unlockProviderKey(f, p)
		if err != nil {
			return driver.EngineSettings{}, err
		}
		defer clear(key)
		if migrating {
			if err = s.writeProviders(f); err != nil {
				return driver.EngineSettings{}, err
			}
		}
		cfg.ProviderKey = string(key)
	}
	return cfg, nil
}

// EffectiveSettings overlays the active connection on legacy engine settings.
// It never reads a credential or changes what the generic settings editor saves.
func (s *Store) EffectiveSettings() (map[string]driver.EngineSettings, error) {
	settings, err := s.Settings()
	if err != nil {
		return nil, err
	}
	cfg, err := s.BuiltinProvider(settings["bqbot"], false)
	if err == nil && cfg.ProviderID != "" {
		settings["bqbot"] = cfg
	}
	return settings, err
}
