package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

func TestProviderServiceCatalogAndLegacySettings(t *testing.T) {
	_, api, _ := newTestService(t, &driver.Builtin{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected catalog request")
		}
		w.Write([]byte(`{"data":[{"id":"from-server"}]}`))
	}))
	defer server.Close()
	p := store.ProviderChange{Action: "save", Name: "本地", Model: "chosen", Preset: "custom", Protocol: driver.Responses, BaseURL: server.URL + "/v1"}
	state, err := api.UpdateProvider(p)
	if err != nil || len(state.Profiles) != 1 || state.Active != state.Profiles[0].ID {
		t.Fatal("save", err)
	}
	got, err := api.Providers()
	if err != nil || got.Active != state.Active || got.Profiles[0].HasKey {
		t.Fatal("list", err)
	}
	catalog, err := api.ModelCatalog("bqbot")
	if err != nil || catalog.Default != "chosen" || catalog.Source != "agent" {
		t.Fatal("catalog", err)
	}
	if err = api.SaveSettings(map[string]driver.EngineSettings{"bqbot": {Models: []string{"legacy"}}}); err != nil {
		t.Fatal(err)
	}
	catalog, err = api.ModelCatalog("bqbot")
	if err != nil || catalog.Default != "chosen" {
		t.Fatal("generic save overwrote connection")
	}
	p.BaseURL = "https://user:password@invalid.invalid"
	_, err = api.UpdateProvider(p)
	statusIs(t, err, 400)
	if _, err = api.UpdateProvider(store.ProviderChange{Action: "remove", ID: state.Active}); err != nil {
		t.Fatal(err)
	}
	cfg, err := api.Settings()
	if err != nil || cfg["bqbot"].Models[0] != "legacy" {
		t.Fatal("lost fallback settings")
	}
}
