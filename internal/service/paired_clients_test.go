package service

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bqbot/internal/driver"
	"bqbot/internal/harness"
	"bqbot/internal/remote"
	"bqbot/internal/store"
	"bqbot/web"
)

func TestPairedClientsShareWorkspace(t *testing.T) {
	server, api, _ := newTestService(t, &driver.Echo{})
	allowed := mustSave(t, api, "allowed")
	other := mustSave(t, api, "other")
	thread, err := server.h.CreateThread(other.ID, "private")
	if err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "team", Name: "Team", Members: []string{allowed.ID}, LeadID: allowed.ID}
	if err := api.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	g, err := remote.Listen(remoteBackend{api, server}, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	var cookie *http.Cookie
	var token string
	call := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, e := json.Marshal(body)
		if e != nil {
			t.Fatal(e)
		}
		req := httptest.NewRequest(method, "https://chat.example"+path, bytes.NewReader(data))
		req.Header.Set("Origin", "https://chat.example")
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, status)
		}
		return w
	}
	// The hosted client runs the very same JS modules as the desktop / mobile assets.
	for _, name := range []string{"start.js", "client.js", "app.js", "webview-compat.js"} {
		script, err := fs.ReadFile(web.Assets, name)
		if err != nil || !bytes.Equal(call("GET", "/"+name, nil, 200).Body.Bytes(), script) {
			t.Fatalf("missing or different hosted module %s", name)
		}
	}
	call("GET", "/api/directory", nil, 401)
	pair := func(native bool) {
		t.Helper()
		code, err := g.PairCode()
		if err != nil {
			t.Fatal(err)
		}
		w := call("POST", "/pair", map[string]any{"code": code, "native": native}, 200)
		if native {
			var v map[string]string
			if json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v["device_token"]) != 64 {
				t.Fatal("native session missing")
			}
			token = v["device_token"]
			cookie = nil
		} else {
			cookie = w.Result().Cookies()[0]
			token = ""
			if strings.Contains(w.Body.String(), "device_token") {
				t.Fatal("browser session exposed in body")
			}
		}
	}
	call("GET", "/api/partner-config?bot="+other.ID, nil, 401)
	call("GET", "/api/computers", nil, 401)
	pair(false)
	dir := call("GET", "/api/directory", nil, 200).Body.String()
	if strings.Contains(dir, thread.ID) {
		t.Fatal("internal task visible in directory")
	}
	for _, want := range []string{allowed.ID, other.ID, room.Name} {
		if !strings.Contains(dir, want) {
			t.Fatalf("missing %q from browser directory", want)
		}
	}
	call("GET", "/api/providers", nil, 200)
	call("POST", "/api/messages?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, map[string]string{"text": "shared history"}, 200)
	pair(true)
	computer := store.ComputerConfig{BotID: other.ID, Provider: "workspace", Enabled: true, URL: "https://private.invalid/mcp", TokenEnv: "PRIVATE_WORKSPACE"}
	if err := server.h.Store.SaveComputer(computer); err != nil {
		t.Fatal(err)
	}
	overview := call("GET", "/api/computers", nil, 200).Body.String()
	for _, want := range []string{other.ID, `"provider":"workspace"`, `"enabled":true`, `"permissions"`} {
		if !strings.Contains(overview, want) {
			t.Fatalf("missing %q from computer overview", want)
		}
	}
	for _, private := range []string{computer.URL, computer.TokenEnv, "host_consent", "error"} {
		if strings.Contains(overview, private) {
			t.Fatal("computer overview exposed private configuration")
		}
	}
	call("POST", "/api/computers", computer, 404)
	call("POST", "/api/computers/"+other.ID+"/action", nil, 404)
	// Only the local desktop service can issue a control code. Make the test
	// workspace deliberately offline so a valid grant cannot perform real input.
	t.Setenv(computer.TokenEnv, "")
	server.remoteMu.Lock()
	server.remote = g
	server.remoteMu.Unlock()
	shot := map[string]any{"bot_id": other.ID, "action": map[string]string{"kind": "screenshot"}}
	call("POST", "/v1/remote/phone-control", map[string]string{"bot_id": other.ID}, 404)
	call("POST", "/api/computer-action", shot, 403)
	code, err := api.PhoneControl(other.ID)
	if err != nil || len(code) != 8 {
		t.Fatal("desktop could not issue a control code", err)
	}
	shot["code"] = code
	call("POST", "/api/computer-action", shot, 502)
	delete(shot, "code")
	if _, err := api.PhoneControl(""); err != nil {
		t.Fatal(err)
	}
	call("POST", "/api/computer-action", shot, 403)
	var config remote.PartnerConfig
	configPath := "/api/partner-config?bot=" + other.ID
	if err := json.Unmarshal(call("GET", configPath, nil, 200).Body.Bytes(), &config); err != nil {
		t.Fatal(err)
	}
	if config.Profile.Name != other.Name || len(config.Engines) == 0 || config.Revision == "" {
		t.Fatal("incomplete partner configuration")
	}
	config.Profile.Name = "Mobile name"
	config.Profile.Persona = "Test role"
	update := map[string]any{"revision": config.Revision, "profile": config.Profile}
	call("POST", configPath, update, 200)
	changed, err := server.h.Bot(other.ID)
	if err != nil || changed.Name != config.Profile.Name || changed.Persona != config.Profile.Persona {
		t.Fatal("profile was not saved", err)
	}
	call("POST", configPath, update, 400)
	call("POST", "/api/partner-config?bot=missing", update, 400)
	if strings.Contains(call("GET", "/api/directory", nil, 200).Body.String(), config.Profile.Persona) {
		t.Fatal("directory leaked persona")
	}
	got := call("GET", "/api/conversation?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, nil, 200)
	if !strings.Contains(got.Body.String(), "shared history") {
		t.Fatal("native client did not see the browser message")
	}
	call("POST", "/api/messages?scope=thread&id="+thread.ID+"&bot="+allowed.ID, map[string]string{"text": "wrong thread"}, 403)
	call("POST", "/api/messages?scope=room&id=team", map[string]string{"text": "shared room"}, 200)
	call("POST", "/api/threads", map[string]string{"bot": allowed.ID, "title": "New"}, 404)
	key := "paired-provider-fixture"
	provider := store.ProviderChange{Action: "save", Name: "test provider", Preset: "custom", Protocol: driver.Responses, BaseURL: "https://example.invalid/v1", Model: "test", APIKey: &key}
	saved := call("POST", "/api/providers", provider, 200)
	if strings.Contains(saved.Body.String(), key) || !strings.Contains(saved.Body.String(), `"has_key":true`) {
		t.Fatal("provider key not write-only")
	}
	call("GET", "/api/providers", nil, 200)
	file := driver.Attachment{Name: "note.md", MIME: driver.FileMIME, Data: "IyBOb3Rl"}
	call("POST", "/api/messages?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, harness.ChatInput{Attachments: []driver.Attachment{file}}, 200)
	histogram := call("GET", "/api/conversation?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, nil, 200)
	if !strings.Contains(histogram.Body.String(), "note.md") || histogram.Header().Get("ETag") == "" {
		t.Fatal("missing file or revision")
	}

	future := mustSave(t, api, "future")
	roomResult := call("POST", "/api/rooms", map[string]any{"name": "Future room", "members": []string{future.ID}, "lead_id": future.ID}, 200)
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(roomResult.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatal("room was not created", err)
	}
	dir = call("GET", "/api/directory", nil, 200).Body.String()
	for _, want := range []string{allowed.ID, other.ID, room.ID, future.ID, created.ID, `"workspace":true`, `"providers":true`, `"can_create":true`} {
		if !strings.Contains(dir, want) {
			t.Fatalf("missing %q from workspace directory", want)
		}
	}
	call("GET", "/api/providers", nil, 200)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+other.ID, nil, 403)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+future.ID, nil, 403)
	call("GET", "/api/conversation?scope=thread&id="+thread.ID+"&bot="+thread.ID, nil, 403)
	call("GET", "/api/conversation?scope=room&id=missing", nil, 403)
	call("GET", "/api/conversation?scope=room&id="+created.ID, nil, 200)
	call("POST", "/api/threads", map[string]string{"bot": future.ID, "title": "Future thread"}, 404)
	call("POST", "/api/messages?scope=thread&id="+future.ID+"&bot="+future.ID, map[string]string{"text": "workspace hello"}, 200)
	call("GET", "/v1/remote", nil, 404)

	g.Revoke()
	call("GET", "/api/directory", nil, 401)
}
