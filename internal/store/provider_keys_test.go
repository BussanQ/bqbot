package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"bqbot/internal/driver"
)

func TestProviderLegacyKeyMigration(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Match the previous on-disk format, including a shared vault and an
	// explicit per-profile vault from an earlier key rotation.
	master1 := bytes.Repeat([]byte{1}, 32)
	master2 := bytes.Repeat([]byte{2}, 32)
	oldProfile := func(id, vault string, master []byte) savedProvider {
		p := savedProvider{ProviderProfile: ProviderProfile{ID: id, Name: id, Preset: "custom", Protocol: driver.Responses, BaseURL: "https://provider.invalid/v1", Model: "demo"}, LegacyVault: vault}
		block, err := aes.NewCipher(master)
		if err != nil {
			t.Fatal(err)
		}
		aead, err := cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			t.Fatal(err)
		}
		p.Sealed = aead.Seal(nil, nil, []byte("fixture-"+id), p.binding())
		return p
	}
	first := oldProfile("first", "", master1)
	second := oldProfile("second", "vault2", master2)
	third := oldProfile("third", "vault1", master1)
	legacy := providerFile{Active: first.ID, LegacyVault: "vault1", Profiles: []savedProvider{first, second, third}}
	if err := s.writeProviders(legacy); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "providers.json")
	read := func() []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	before := read()
	s.legacyProviderKey = nil
	if state, err := s.Providers(); err != nil || !state.Profiles[0].HasKey {
		t.Fatal("read-only metadata", err)
	}
	if _, err := s.BuiltinProvider(driver.EngineSettings{}, false); err != nil {
		t.Fatal(err)
	}
	available := map[string][]byte{}
	s.legacyProviderKey = func(id string) ([]byte, error) {
		if key := available[id]; key != nil {
			return bytes.Clone(key), nil
		}
		return nil, errors.New("locked")
	}
	if _, err := s.BuiltinProvider(driver.EngineSettings{}, true); err == nil || !bytes.Equal(read(), before) {
		t.Fatal("failed migration changed the original configuration")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".config.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("metadata or an unreadable legacy key created a local master")
	}
	available["vault1"] = master1
	cfg, err := s.BuiltinProvider(driver.EngineSettings{}, true)
	if err != nil || cfg.ProviderKey != "fixture-first" {
		t.Fatal("first use did not restore the active credential", err)
	}
	var mixed providerFile
	if err := json.Unmarshal(read(), &mixed); err != nil {
		t.Fatal(err)
	}
	if mixed.LegacyVault != "" || mixed.Profiles[0].LegacyVault != "" || bytes.Equal(mixed.Profiles[0].Sealed, first.Sealed) || mixed.Profiles[1].LegacyVault != "vault2" || !bytes.Equal(mixed.Profiles[1].Sealed, second.Sealed) {
		t.Fatal("incorrect migration of a store with multiple vaults")
	}
	local, err := os.ReadFile(filepath.Join(dir, ".config.key"))
	if err != nil || len(local) != 32 || bytes.Equal(local, master1) {
		t.Fatal("missing independent local master", err)
	}
	before = read()
	if _, err := s.UpdateProvider(ProviderChange{Action: "activate", ID: second.ID}); err == nil || !bytes.Equal(read(), before) {
		t.Fatal("failed activation changed the store")
	}
	available["vault2"] = master2
	if _, err := s.UpdateProvider(ProviderChange{Action: "activate", ID: second.ID}); err != nil {
		t.Fatal("retry activation", err)
	}
	v := ProviderChange{Action: "save", ID: third.ID, Name: "renamed", Preset: third.Preset, Protocol: third.Protocol, BaseURL: third.BaseURL, Model: third.Model}
	if _, err := s.UpdateProvider(v); err != nil {
		t.Fatal("save without re-entering the legacy key", err)
	}
	if bytes.Contains(read(), []byte("vault")) || bytes.Contains(read(), []byte("fixture-")) {
		t.Fatal("migrated file contains a vault reference or a plaintext credential")
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	reopened.legacyProviderKey = nil
	for _, p := range legacy.Profiles {
		if _, err := reopened.UpdateProvider(ProviderChange{Action: "activate", ID: p.ID}); err != nil {
			t.Fatal(err)
		}
		cfg, err := reopened.BuiltinProvider(driver.EngineSettings{}, true)
		if err != nil || cfg.ProviderKey != "fixture-"+p.ID {
			t.Fatal("migrated credential failed after restart", err)
		}
	}
}

func TestProviderLocalMasterFailures(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v := ProviderChange{Action: "save", Name: "test", Preset: "custom", Protocol: driver.Responses, BaseURL: "https://provider.invalid/v1", Model: "demo"}
	if _, err = s.UpdateProvider(v); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.dir, ".config.key")
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an anonymous profile created a master")
	}
	secret := "fixture"
	v.APIKey = &secret
	if _, err := s.UpdateProvider(v); err != nil {
		t.Fatal(err)
	}
	state, err := s.UpdateProvider(v)
	if err != nil {
		t.Fatal(err)
	}
	v.ID = state.Active
	before, err := os.ReadFile(filepath.Join(s.dir, "providers.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	checkRejected := func() {
		t.Helper()
		if _, err := s.BuiltinProvider(driver.EngineSettings{}, true); err == nil {
			t.Fatal("unlocked a credential without a valid master")
		}
		if _, err := s.UpdateProvider(v); err == nil {
			t.Fatal("replaced the master needed by another local profile")
		}
		got, err := os.ReadFile(filepath.Join(s.dir, "providers.json"))
		if err != nil || !bytes.Equal(got, before) {
			t.Fatal("failed save changed the encrypted profiles", err)
		}
	}
	checkRejected()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("recreated a missing master despite other local credentials")
	}
	invalid := []byte("incomplete")
	if err := os.WriteFile(path, invalid, 0o600); err != nil {
		t.Fatal(err)
	}
	checkRejected()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, invalid) {
		t.Fatal("overwrote the invalid master", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(path, make([]byte, 32), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		checkRejected()
		target := filepath.Join(t.TempDir(), "other")
		if err := os.Rename(path, target); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		checkRejected()
	}
}

func TestProviderMasterConcurrentCreation(t *testing.T) {
	dir := t.TempDir()
	var keys [12][]byte
	var errs [12]error
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range keys {
		wg.Go(func() {
			<-start
			s, err := Open(dir)
			if err != nil {
				errs[i] = err
				return
			}
			keys[i], errs[i] = s.providerMasterKey(true)
		})
	}
	close(start)
	wg.Wait()
	for i := range keys {
		if errs[i] != nil || len(keys[i]) != 32 || !bytes.Equal(keys[i], keys[0]) {
			t.Fatal("concurrent initialization did not retain one complete master", errs[i])
		}
	}
	left, err := filepath.Glob(filepath.Join(dir, ".config.key-*"))
	if err != nil || len(left) != 0 {
		t.Fatal("temporary master files left after initialization", err)
	}
}
