package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bqbot/internal/computer"
	"bqbot/internal/store"
)

type fakeControl struct {
	fakeBackend
	calls []string
}

func (f *fakeControl) ControlComputer(ctx context.Context, c store.ComputerConfig, a computer.Action) (computer.Result, error) {
	f.calls = append(f.calls, c.BotID+":"+a.Kind)
	return computer.Result{Width: 1024, Height: 768}, ctx.Err()
}

func TestPhoneComputerGrant(t *testing.T) {
	backend := &fakeControl{}
	g, err := Listen(backend, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	pair := func(native bool) string {
		code, err := g.PairCode()
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"code": code, "native": native})
		w := request(g, "POST", "/pair", string(body), nil)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		if !native {
			return w.Result().Cookies()[0].Value
		}
		var v map[string]string
		if json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal("pair failed")
		}
		return v["device_token"]
	}
	first, second, browser := pair(true), pair(true), pair(false)
	post := func(device, id, code string, a computer.Action, want int) {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"bot_id": id, "code": code, "action": a})
		req := httptest.NewRequest("POST", "https://chat.example/api/computer-action", bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://chat.example")
		if device == browser {
			req.AddCookie(&http.Cookie{Name: "bqbot_device", Value: device})
		} else {
			req.Header.Set("Authorization", "Bearer "+device)
		}
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d, want %d", a.Kind, w.Code, want)
		}
	}
	cfg := store.ComputerConfig{BotID: "one", Provider: "host", Enabled: true}
	if _, err := g.ComputerCode(cfg); err == nil {
		t.Fatal("missing host consent")
	}
	cfg.HostConsent = true
	issue := func() string {
		code, err := g.ComputerCode(cfg)
		if err != nil || len(code) != 8 {
			t.Fatal("issue failed")
		}
		return code
	}
	shot := computer.Action{Kind: "screenshot"}
	code := issue()
	post(first, "one", "", shot, 403)
	post(browser, "one", code, shot, 403)
	post(first, "two", code, shot, 403)
	post(first, "one", code, computer.Action{Kind: "click"}, 400)
	post(first, "one", code, shot, 200)
	post(second, "one", code, shot, 403)
	post(first, "one", "", computer.Action{Kind: "browser_tabs"}, 400)
	post(first, "one", "", computer.Action{Kind: "click", X: -1}, 400)
	for _, a := range []computer.Action{{Kind: "click", X: 10, Y: 20}, {Kind: "key", Key: "Return"}, {Kind: "type", Text: "hello"}, {Kind: "scroll", Direction: "down"}} {
		post(first, "one", "", a, 200)
	}
	g.RevokeComputer("one")
	post(first, "one", "", shot, 403)
	code = issue()
	for range 5 {
		post(first, "one", "00000000", shot, 403)
	}
	post(first, "one", code, shot, 403)
	code = issue()
	g.control.expires = time.Now().Add(-time.Second)
	post(first, "one", code, shot, 403)
	post(second, "one", issue(), shot, 200)
	g.control.cancel()
	post(second, "one", "", shot, 403)
	if len(backend.calls) != 6 {
		t.Fatal(backend.calls)
	}
}
