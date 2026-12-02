package remote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

type fakeBackend struct{ sent string }

func (f *fakeBackend) Bots() ([]store.Bot, error) {
	return []store.Bot{{ID: "one", Name: "One", Persona: "private"}, {ID: "two", Name: "Two"}}, nil
}
func (f *fakeBackend) Transcript(id string) ([]store.Message, error) {
	return []store.Message{{Role: "assistant", Text: "hello"}}, nil
}
func (f *fakeBackend) Send(id, text string, _ []driver.Attachment, _ string) (store.Message, error) {
	f.sent = id
	return store.Message{ID: "message"}, nil
}
func request(g *Gateway, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://chat.example"+path, strings.NewReader(body))
	r.Header.Set("Origin", "https://chat.example")
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w
}
func TestPairWorkspaceAndRevocation(t *testing.T) {
	backend := &fakeBackend{}
	g, err := Listen(backend, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	code, err := g.PairCode()
	if err != nil {
		t.Fatal(err)
	}
	paired := request(g, "POST", "/pair", `{"code":"`+code+`"}`, nil)
	if paired.Code != 200 {
		t.Fatal(paired.Code)
	}
	cookie := paired.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("insecure cookie")
	}
	if got := request(g, "POST", "/pair", `{"code":"`+code+`"}`, nil).Code; got != 401 {
		t.Fatal("code reused", got)
	}
	bots := request(g, "GET", "/bots", "", cookie)
	if bots.Code != 200 || strings.Contains(bots.Body.String(), "private") || !strings.Contains(bots.Body.String(), "Two") {
		t.Fatal(bots.Body.String())
	}
	if got := request(g, "POST", "/send", `{"bot":"missing","text":"hello"}`, cookie).Code; got != 403 {
		t.Fatal("unknown bot accepted", got)
	}
	if got := request(g, "POST", "/send", `{"bot":"one","text":"hello"}`, cookie).Code; got != 202 || backend.sent != "one" {
		t.Fatal(got)
	}
	for _, path := range []string{"/v1/settings", "/v1/bots/one/approvals/id", "/v1/remote"} {
		if got := request(g, "GET", path, "", cookie).Code; got != 404 {
			t.Fatal("privileged endpoint", path, got)
		}
	}
	r := httptest.NewRequest("POST", "https://chat.example/send", strings.NewReader(`{"bot":"one","text":"hello"}`))
	r.AddCookie(cookie)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("missing origin accepted")
	}
	g.Revoke()
	if got := request(g, "GET", "/bots", "", cookie).Code; got != 401 {
		t.Fatal("revoked session", got)
	}
}
func TestPairLimitsAndExpiry(t *testing.T) {
	g, err := Listen(&fakeBackend{}, "127.0.0.1:0", "https://chat.example")
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	code, _ := g.PairCode()
	for range 5 {
		request(g, "POST", "/pair", `{"code":"wrong"}`, nil)
	}
	if got := request(g, "POST", "/pair", `{"code":"`+code+`"}`, nil).Code; got != 401 {
		t.Fatal("attempt limit", got)
	}
	code, _ = g.PairCode()
	g.expires = time.Now().Add(-time.Second)
	if got := request(g, "POST", "/pair", `{"code":"`+code+`"}`, nil).Code; got != 401 {
		t.Fatal("expired code", got)
	}
	for _, origin := range []string{"http://example.com", "https://user:secret@example.com", "https://example.com/path"} {
		if bad, err := Listen(&fakeBackend{}, "127.0.0.1:0", origin); err == nil {
			bad.Close()
			t.Fatal(origin)
		}
	}
	data, _ := json.Marshal(g.State())
	if strings.Contains(string(data), "code") {
		t.Fatal("code in state")
	}
}

func deviceRequest(g *Gateway, method, path, body, token string) int {
	r := httptest.NewRequest(method, g.origin+path, strings.NewReader(body))
	r.Header.Set("Origin", g.origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	return w.Code
}

func TestDeviceGrantsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	start := func() *Gateway {
		t.Helper()
		g, err := listenProxy(&fakeBackend{}, "127.0.0.1:0", "https://chat.example", dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { g.Close() })
		return g
	}
	pair := func(g *Gateway) string {
		t.Helper()
		code, err := g.PairCode()
		if err != nil {
			t.Fatal(err)
		}
		w := request(g, "POST", "/pair", `{"code":"`+code+`","native":true}`, nil)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		var reply struct {
			Token string `json:"device_token"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || len(reply.Token) != 64 || len(w.Result().Cookies()) != 0 {
			t.Fatal("invalid mobile pairing response")
		}
		token := reply.Token
		path := filepath.Join(dir, "paired-devices.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0600 || strings.Contains(string(data), token) || strings.Contains(string(data), code) || !strings.Contains(string(data), deviceDigest(token)) {
			t.Fatal("unsafe stored device record")
		}
		return token
	}
	g := start()
	first, second := pair(g), pair(g)
	g.Close()
	g = start()
	if deviceRequest(g, "GET", "/bots", "", first) != 200 || g.State().Devices != 2 {
		t.Fatal("restart lost devices")
	}
	if deviceRequest(g, "POST", "/logout", "{}", first) != 200 {
		t.Fatal("logout failed")
	}
	g.Close()
	g = start()
	if deviceRequest(g, "GET", "/bots", "", first) != 401 || deviceRequest(g, "GET", "/bots", "", second) != 200 {
		t.Fatal("logout was not specific and persistent")
	}
	if err := g.Revoke(); err != nil {
		t.Fatal(err)
	}
	g.Close()
	g = start()
	if deviceRequest(g, "GET", "/bots", "", second) != 401 {
		t.Fatal("revoked device restored")
	}
}

func TestLegacyMobileGrantMigration(t *testing.T) {
	dir := t.TempDir()
	const origin = "https://chat.example"
	phone, browser, expired := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	path := filepath.Join(dir, "paired-devices.json")
	now := time.Now()
	data, err := json.Marshal(map[string]any{"origin": origin, "trust": "system", "sessions": map[string]time.Time{
		deviceDigest(phone): now.Add(time.Hour), deviceDigest(browser): now.Add(time.Hour), deviceDigest(expired): now.Add(-time.Hour),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	start := func(origin string) *Gateway {
		t.Helper()
		g, err := listenProxy(&fakeBackend{}, "127.0.0.1:0", origin, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { g.Close() })
		return g
	}
	g := start(origin)
	cookie := func(value string) *http.Cookie { return &http.Cookie{Name: "bqbot_device", Value: value} }
	if request(g, "GET", "/bots", "", cookie(browser)).Code != 200 || deviceRequest(g, "GET", "/bots", "", expired) != 401 || deviceRequest(g, "GET", "/bots", "", phone) != 200 {
		t.Fatal("legacy grant migration")
	}
	g.Close()
	other := start("https://elsewhere.example")
	if deviceRequest(other, "GET", "/bots", "", phone) != 401 {
		t.Fatal("cross-origin grant")
	}
	other.Close()
	g = start(origin)
	d := g.sessions[deviceDigest(phone)]
	if d.Kind != "mobile" || !d.Expires.IsZero() || d.expired(now.AddDate(50, 0, 0)) || deviceRequest(g, "GET", "/bots", "", phone) != 200 {
		t.Fatal("mobile grant not durable")
	}
	if request(g, "GET", "/bots", "", cookie(phone)).Code != 401 || !g.sessions[deviceDigest(browser)].expired(now.AddDate(0, 0, 1)) {
		t.Fatal("cookie access was extended")
	}
	code, _ := g.PairCode()
	w := request(g, "POST", "/pair", `{"code":"`+code+`"}`, nil)
	c := w.Result().Cookies()[0]
	if !g.sessions[deviceDigest(c.Value)].expired(now.Add(25*time.Hour)) || deviceRequest(g, "GET", "/bots", "", c.Value) != 401 {
		t.Fatal("new browser grant promoted")
	}
}
