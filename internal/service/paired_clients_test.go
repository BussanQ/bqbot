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

func TestPairedClientsShareScopedChat(t *testing.T) {
	server, api, _ := newTestService(t, &driver.Echo{})
	allowed := mustSave(t, api, "allowed")
	other := mustSave(t, api, "other")
	thread, err := api.CreateThread(other.ID, "private")
	if err != nil {
		t.Fatal(err)
	}
	room := store.Room{ID: "team", Name: "Team", Members: []string{allowed.ID}, LeadID: allowed.ID}
	if err := api.SaveRoom(room); err != nil {
		t.Fatal(err)
	}
	g, err := remote.Listen(remoteBackend{api, server.h}, "127.0.0.1:0", "https://chat.example")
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
	script, _ := fs.ReadFile(web.Assets, "app.js")
	if !bytes.Equal(call("GET", "/app.js", nil, 200).Body.Bytes(), script) {
		t.Fatal("different entry module")
	}
	call("GET", "/api/directory", nil, 401)
	pair := func(options remote.PairOptions, native bool) {
		t.Helper()
		code, err := g.PairDevice(options)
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
	pair(remote.PairOptions{BotIDs: []string{allowed.ID}}, false)
	dir := call("GET", "/api/directory", nil, 200).Body.String()
	if strings.Contains(dir, other.ID) || strings.Contains(dir, room.Name) {
		t.Fatal("unpaired directory entries")
	}
	call("GET", "/api/providers", nil, 403)
	call("POST", "/api/threads", map[string]string{"bot": allowed.ID, "title": "new"}, 403)
	call("GET", "/api/conversation?scope=room&id=team", nil, 403)
	call("POST", "/api/messages?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, map[string]string{"text": "shared history"}, 200)
	pair(remote.PairOptions{BotIDs: []string{allowed.ID}, RoomIDs: []string{room.ID}, Threads: true, Providers: true}, true)
	got := call("GET", "/api/conversation?scope=thread&id="+allowed.ID+"&bot="+allowed.ID, nil, 200)
	if !strings.Contains(got.Body.String(), "shared history") {
		t.Fatal("native client did not see the browser message")
	}
	call("POST", "/api/messages?scope=thread&id="+thread.ID+"&bot="+allowed.ID, map[string]string{"text": "wrong thread"}, 403)
	call("POST", "/api/messages?scope=room&id=team", map[string]string{"text": "shared room"}, 200)
	call("POST", "/api/threads", map[string]string{"bot": allowed.ID, "title": "New"}, 200)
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

	g.Revoke()
	call("GET", "/api/directory", nil, 401)
}
