package service

import (
	"net/http"
	"testing"

	"bqbot/internal/remote"
)

func TestRemoteManagementLifecycle(t *testing.T) {
	server, client, _ := newTestService(t, nil)
	state, err := client.RemoteState()
	if err != nil || state.Enabled {
		t.Fatal(state, err)
	}
	_, err = client.PairDevice()
	statusIs(t, err, http.StatusBadRequest)
	_, err = client.EnableRemote("http://insecure.example")
	statusIs(t, err, http.StatusBadRequest)
	gateway, err := remote.Listen(client, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	server.remoteMu.Lock()
	server.remote = gateway
	server.remoteMu.Unlock()
	state, err = client.RemoteState()
	if err != nil || !state.Enabled || state.Origin != "https://chat.example" {
		t.Fatal(state, err)
	}
	for _, old := range []map[string]any{
		{"bot_ids": []string{"one"}}, {"room_ids": []string{"team"}}, {"threads": true}, {"providers": true},
	} {
		statusIs(t, client.do("POST", "/v1/remote/pair", old, nil), http.StatusBadRequest)
	}
	offer, err := client.PairingOffer()
	if err != nil || len(offer.Code) != 10 || offer.Trust != "system" || offer.Origin != state.Origin || offer.Version != 1 {
		t.Fatal("pairing failed", err)
	}
	if err = client.RevokeRemote(); err != nil {
		t.Fatal(err)
	}
	if err = client.DisableRemote(); err != nil {
		t.Fatal(err)
	}
	state, err = client.RemoteState()
	if err != nil || state.Enabled {
		t.Fatal(state, err)
	}
	if err = client.DisableRemote(); err != nil {
		t.Fatal("disable should be idempotent", err)
	}
}
