package remote

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Old session files only recorded an expiry. A valid legacy grant becomes a
// mobile grant when the paired app presents its bearer token after the upgrade.
type deviceGrant struct {
	Kind    string    `json:"kind"`
	Origin  string    `json:"origin"`
	Trust   string    `json:"trust"`
	Expires time.Time `json:"expires,omitzero"`
}

func (d deviceGrant) expired(now time.Time) bool {
	return d.Kind != "mobile" && !d.Expires.After(now)
}

type deviceRecords struct {
	Version  int                    `json:"version"`
	Sessions map[string]deviceGrant `json:"sessions"`
}

// RevokeStoredDevices removes saved grants when the gateway is offline.
func RevokeStoredDevices(dir string) error {
	if dir == "" {
		return nil
	}
	err := os.Remove(filepath.Join(dir, "paired-devices.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (g *Gateway) loadSessions() error {
	if g.sessionDir == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(g.sessionDir, "paired-devices.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return err
	}
	var saved deviceRecords
	switch header.Version {
	case 0:
		var old struct {
			Origin   string               `json:"origin"`
			Trust    string               `json:"trust"`
			Sessions map[string]time.Time `json:"sessions"`
		}
		if err := json.Unmarshal(data, &old); err != nil {
			return err
		}
		saved.Sessions = make(map[string]deviceGrant, len(old.Sessions))
		for key, exp := range old.Sessions {
			saved.Sessions[key] = deviceGrant{Kind: "legacy", Origin: old.Origin, Trust: old.Trust, Expires: exp}
		}
	case 2:
		if err := json.Unmarshal(data, &saved); err != nil {
			return err
		}
	default:
		return errors.New("unsupported saved device record version")
	}
	now := time.Now()
	for key, grant := range saved.Sessions {
		hash, err := hex.DecodeString(key)
		if err != nil || len(hash) != 32 || grant.Origin == "" || grant.Trust == "" ||
			(grant.Kind != "mobile" && grant.Kind != "browser" && grant.Kind != "legacy") {
			return errors.New("invalid saved device record")
		}
		if !grant.expired(now) {
			g.sessions[key] = grant
		}
	}
	if header.Version == 0 || len(g.sessions) != len(saved.Sessions) {
		return g.saveSessions(g.sessions)
	}
	return nil
}

// Write the new grant set before acknowledging pairing, logout or revocation.
func (g *Gateway) saveSessions(next map[string]deviceGrant) error {
	if g.sessionDir == "" {
		return nil
	}
	if len(next) == 0 {
		return RevokeStoredDevices(g.sessionDir)
	}
	if err := os.MkdirAll(g.sessionDir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(g.sessionDir, ".paired-devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(deviceRecords{Version: 2, Sessions: next})
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(g.sessionDir, "paired-devices.json"))
}

// authorizeDevice also migrates a still-valid legacy bearer token on first use.
func (g *Gateway) authorizeDevice(key string, bearer bool) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	d, ok := g.sessions[key]
	if !ok || g.closed || d.Origin != g.origin || d.Trust != g.pairTrust {
		return false, nil
	}
	if d.expired(time.Now()) {
		delete(g.sessions, key)
		return false, nil
	}
	switch d.Kind {
	case "mobile":
		return bearer, nil
	case "browser":
		return !bearer, nil
	case "legacy":
		if bearer {
			d.Kind, d.Expires = "mobile", time.Time{}
			next := maps.Clone(g.sessions)
			next[key] = d
			if err := g.saveSessions(next); err != nil {
				return false, err
			}
			g.sessions = next
		}
		return true, nil
	default:
		return false, nil
	}
}
