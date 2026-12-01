package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"bqbot/internal/driver"
)

func TestProviderEncryptedLifecycle(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.legacyProviderKey = nil // Local profiles must never consult the legacy keyring.
	secret := "test-only-provider-credential"
	v := ProviderChange{Action: "save", Name: "主连接", Preset: "custom", Protocol: driver.Responses, BaseURL: "https://one.example/v1/", Model: "demo", APIKey: &secret}
	state, err := s.UpdateProvider(v)
	if err != nil || len(state.Profiles) != 1 || !state.Profiles[0].HasKey {
		t.Fatal("initial save", err)
	}
	v.ID = state.Active
	raw, err := os.ReadFile(filepath.Join(dir, "providers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(secret)) || !bytes.Contains(raw, []byte("sealed")) || bytes.Contains(raw, []byte("vault")) {
		t.Fatal("credential storage")
	}
	masterPath := filepath.Join(dir, ".config.key")
	master, err := os.ReadFile(masterPath)
	if err != nil || len(master) != 32 || bytes.Contains(raw, master) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString(master))) {
		t.Fatal("master key storage", err)
	}
	for _, name := range []string{"providers.json", ".config.key"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
			t.Fatal("private file", name, err)
		}
	}
	view, _ := json.Marshal(state)
	if bytes.Contains(view, []byte(secret)) || bytes.Contains(view, []byte("vault")) || bytes.Contains(view, []byte("sealed")) {
		t.Fatal("public state contains key material")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	reopened.legacyProviderKey = nil
	active, err := reopened.BuiltinProvider(driver.EngineSettings{}, true)
	if err != nil || active.ProviderKey != secret || active.Models[0] != "demo" {
		t.Fatal("reopen did not restore credential")
	}
	wire, _ := json.Marshal(active)
	if bytes.Contains(wire, []byte(secret)) {
		t.Fatal("runtime credential serialized")
	}
	v.APIKey = nil
	v.Name = "新名称"
	if _, err = s.UpdateProvider(v); err != nil {
		t.Fatal(err)
	}
	v.BaseURL = "https://two.example/v1"
	if _, err = s.UpdateProvider(v); !errors.Is(err, ErrProviderInput) {
		t.Fatal("allowed old credential on new endpoint")
	}
	v.BaseURL = active.BaseURL
	v.Protocol = driver.AnthropicMessages
	if _, err = s.UpdateProvider(v); !errors.Is(err, ErrProviderInput) {
		t.Fatal("allowed old credential on modified protocol")
	}
	v.Protocol = driver.Responses
	// Tampering with the on-disk recipient cannot move the encrypted key to another host.
	original, err := os.ReadFile(filepath.Join(dir, "providers.json"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "providers.json")
	if err = os.WriteFile(file, bytes.ReplaceAll(original, []byte("one.example"), []byte("two.example")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BuiltinProvider(driver.EngineSettings{}, true); err == nil {
		t.Fatal("accepted tampered endpoint")
	}
	if err = os.WriteFile(file, original, 0600); err != nil {
		t.Fatal(err)
	}
	// A lost master can be replaced by explicitly re-entering the only local credential.
	if err := os.Remove(masterPath); err != nil {
		t.Fatal(err)
	}
	if _, err = s.BuiltinProvider(driver.EngineSettings{}, true); err == nil {
		t.Fatal("accepted a missing master")
	}
	v.APIKey = &secret
	if _, err = s.UpdateProvider(v); err != nil {
		t.Fatal(err)
	}
	active, err = s.BuiltinProvider(driver.EngineSettings{}, true)
	if err != nil || active.ProviderKey != secret {
		t.Fatal("could not re-enter the credential after master loss")
	}
	empty := ""
	v.APIKey = &empty
	if state, err = s.UpdateProvider(v); err != nil || state.Profiles[0].HasKey {
		t.Fatal("clear", err)
	}
	legacy := driver.EngineSettings{BaseURL: "https://legacy.example", APIKeyEnv: "BQBOT_TEST"}
	if _, err = s.UpdateProvider(ProviderChange{Action: "activate"}); err != nil {
		t.Fatal(err)
	}
	current, err := s.BuiltinProvider(legacy, true)
	if err != nil || current.APIKeyEnv != legacy.APIKeyEnv {
		t.Fatal("legacy fallback")
	}
	if state, err = s.UpdateProvider(ProviderChange{Action: "remove", ID: v.ID}); err != nil || len(state.Profiles) != 0 {
		t.Fatal("remove", err)
	}
}

func TestProviderSwitchScopesModelOverrides(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := Bot{ID: "first", Name: "伙伴", Engine: "bqbot", Model: "old-model"}
	if err = s.SaveProfile(b); err != nil {
		t.Fatal(err)
	}
	v := ProviderChange{Action: "save", Name: "新连接", Preset: "custom", Protocol: driver.ChatCompletions, BaseURL: "http://localhost:9999/v1", Model: "default-model"}
	state, err := s.UpdateProvider(v)
	if err != nil {
		t.Fatal(err)
	}
	bots, err := s.Bots()
	if err != nil || bots[0].Model != "" || bots[0].ModelProvider != state.Active {
		t.Fatal("old override followed provider")
	}
	bots[0].Model = "pinned"
	if err = s.SaveProfile(bots[0]); err != nil {
		t.Fatal(err)
	}
	if _, err = s.UpdateProvider(v); err != nil {
		t.Fatal(err)
	}
	bots, _ = s.Bots()
	if bots[0].Model != "" {
		t.Fatal("another connection inherited override")
	}
	if _, err = s.UpdateProvider(ProviderChange{Action: "activate", ID: state.Active}); err != nil {
		t.Fatal(err)
	}
	bots, _ = s.Bots()
	if bots[0].Model != "pinned" {
		t.Fatal("saved override lost")
	}
}
