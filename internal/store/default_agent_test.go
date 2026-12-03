package store

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultAgentBootstrap(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	existing := Bot{ID: "bqbot", Name: "Previously installed", Engine: "echo"}
	if err = st.SaveBot(existing); err != nil {
		t.Fatal(err)
	}
	if err = st.EnsureDefaultAgent(); err != nil {
		t.Fatal(err)
	}
	bots, err := st.Bots()
	if err != nil || len(bots) != 2 || bots[0].Name != existing.Name || bots[1].Name != "bqbot" || bots[1].ID == existing.ID || bots[1].Engine != "bqbot" {
		t.Fatalf("upgrade: %+v %v", bots, err)
	}
	id := bots[1].ID
	bots[1].Name = "我的助手"
	if err = st.SaveProfile(bots[1]); err != nil {
		t.Fatal(err)
	}
	if err = st.EnsureDefaultAgent(); err != nil {
		t.Fatal(err)
	}
	bots, err = st.Bots()
	if err != nil || len(bots) != 2 || bots[1].Name != "我的助手" {
		t.Fatal(bots, err)
	}
	if err = st.DeleteBot(id); err != nil {
		t.Fatal(err)
	}
	if err = st.EnsureDefaultAgent(); err != nil {
		t.Fatal(err)
	}
	bots, err = st.Bots()
	if err != nil || len(bots) != 1 || bots[0].Engine != "echo" {
		t.Fatal(bots, err)
	}
}

func TestPrimaryBotUpgradeAndReplacement(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Version-one installs may have renamed the starter before this upgrade.
	starter := Bot{ID: "starter", Name: "Renamed", Engine: "echo"}
	other := Bot{ID: "other", Name: "Editor", Engine: "echo"}
	if err := st.writeBots([]Bot{other, starter}); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(dir, "default-agent-v1.json"), starter.ID); err != nil {
		t.Fatal(err)
	}
	primary := func(s *Store, want string) {
		t.Helper()
		bots, err := s.Bots()
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, b := range bots {
			if b.Primary {
				ids = append(ids, b.ID)
			}
		}
		if len(ids) != 1 || ids[0] != want {
			t.Fatalf("primary %v, want %s", ids, want)
		}
	}
	if err := st.EnsureDefaultAgent(); err != nil {
		t.Fatal(err)
	}
	primary(st, starter.ID)
	if err := st.SetPrimaryBot(other.ID); err != nil {
		t.Fatal(err)
	}
	starter.Primary = true
	if err := st.SaveProfile(starter); err != nil {
		t.Fatal(err)
	}
	if b, err := st.CloneBot(other.ID); err != nil || b.Primary {
		t.Fatalf("clone: %+v, %v", b, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.EnsureDefaultAgent(); err != nil {
		t.Fatal(err)
	}
	primary(reopened, other.ID)
	if err := reopened.DeleteBot(other.ID); err != nil {
		t.Fatal(err)
	}
	primary(reopened, starter.ID)
}

func TestLegacyBotModeIsRemovedOnUpgrade(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.botsPath(), []byte(`[{"id":"old","name":"Ada","engine":"echo","approval_mode":"ask","future_setting":"preserve"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	bots, err := st.Bots()
	if err != nil || len(bots) != 1 || bots[0].Name != "Ada" {
		t.Fatal(bots, err)
	}
	if err := st.MigrateBotProfiles(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(st.botsPath())
	if err != nil || bytes.Contains(data, []byte("approval_mode")) || !bytes.Contains(data, []byte("preserve")) {
		t.Fatal("retired tool setting persisted", err)
	}
}
