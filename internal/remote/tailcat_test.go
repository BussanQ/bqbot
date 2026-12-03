package remote

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"bqbot/internal/harness"
	"bqbot/internal/store"
	"bqbot/mobile/chatlink"
	"github.com/tailscale/tailcat"
	"tailscale.com/derp/derpserver"
	"tailscale.com/envknob"
	"tailscale.com/tailcfg"
	"tailscale.com/types/key"
)

type relayChat struct {
	chatBackend
	mu       sync.Mutex
	messages []store.Message
}

func (*relayChat) Bots() ([]store.Bot, error) { return []store.Bot{{ID: "one"}}, nil }
func (b *relayChat) SubmitChat(_, _ string, input harness.ChatInput) (store.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m := store.Message{ID: "message", Role: "user", Text: input.Text}
	b.messages = append(b.messages, m)
	return m, nil
}
func (b *relayChat) ConversationSnapshot(string, bool) (harness.Update, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return harness.Update{Messages: append([]store.Message(nil), b.messages...)}, nil
}

// Pair on a real LAN HTTPS socket, turn it off, and send and read a message
// through a real DERP server with no advertised direct endpoints.
func TestPairedChatOverTailcatRelay(t *testing.T) {
	envknob.SetenvForTest(t, "TS_DEBUG_OMIT_LOCAL_ADDRS", "true")
	envknob.SetenvForTest(t, "TS_DISABLE_PORTMAPPER", "true")
	derp := derpserver.New(key.NewNode(), func(string, ...any) {})
	hub := httptest.NewTLSServer(derpserver.Handler(derp))
	t.Cleanup(func() { derp.Close(); hub.Close() })
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	origin := "https://" + ln.Addr().String()
	dir := t.TempDir()
	identity, err := lanCertificate(dir, netip.MustParseAddr("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	k := tailcat.NewPrivateKey()
	k.Public.RegionID = 1
	k.Public.Region = []*tailcfg.DERPRegion{{RegionID: 1, RegionCode: "local", Nodes: []*tailcfg.DERPNode{{
		Name: "local", RegionID: 1, HostName: "127.0.0.1", IPv4: "127.0.0.1", IPv6: "none", STUNPort: -1,
		DERPPort: hub.Listener.Addr().(*net.TCPAddr).Port, InsecureForTests: true,
	}}}}
	record, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishCertFile(tunnelKeyPath(dir, origin), record); err != nil {
		t.Fatal(err)
	}
	g, err := serveGateway(&relayChat{}, origin, ln, &tls.Config{Certificates: []tls.Certificate{identity.cert}, MinVersion: tls.VersionTLS12}, identity.publicPath, identity.pin, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	offer, err := g.PairingOffer()
	if err != nil {
		t.Fatal(err)
	}
	var phone chatlink.Transport
	t.Cleanup(phone.Close)
	call := func(pin, route, path, token, body string, status int) *chatlink.Reply {
		t.Helper()
		r, err := phone.Request(offer.Origin, pin, route, path, token, body, "")
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if r.Status != status {
			t.Fatalf("%s: status %d, want %d", path, r.Status, status)
		}
		return r
	}
	paired := call(offer.Trust, "", "/pair", "", `{"native":true,"code":"`+offer.Code+`"}`, 200)
	var credentials struct {
		Token   string `json:"device_token"`
		Tailcat string `json:"tailcat"`
	}
	if json.Unmarshal([]byte(paired.Text), &credentials) != nil || len(credentials.Token) != 64 || credentials.Tailcat != string(k.Public.Addr()) {
		t.Fatal("pairing did not return this gateway's bearer and tunnel")
	}
	token, route := credentials.Token, credentials.Tailcat
	for _, public := range []any{offer, g.State()} {
		data, err := json.Marshal(public)
		if err != nil || strings.Contains(string(data), route) {
			t.Fatal("public pairing information exposed the shared tunnel key")
		}
	}
	for _, path := range []string{"/pair", "/v1/status", "/api/directory"} {
		r := httptest.NewRequest("GET", origin+path, nil)
		r.AddCookie(&http.Cookie{Name: "bqbot_device", Value: token})
		if path != "/api/directory" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		g.tunnel.server.Handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unexpected tunnel access to %s", path)
		}
	}
	const q = "?scope=thread&id=one&bot=one"
	call(offer.Trust, "", "/api/mobile-route", token, "", 200)
	call(offer.Trust, route, "/api/messages"+q, token, `{"text":"at home"}`, 200)
	if err := g.server.Close(); err != nil {
		t.Fatal(err)
	} // only the LAN listener
	away := strings.Repeat("away", 2048)
	call(offer.Trust, route, "/api/messages"+q, token, `{"text":"`+away+`"}`, 200)
	page := call(offer.Trust, route, "/api/conversation"+q, token, "", 200)
	var view chatView
	if json.Unmarshal([]byte(page.Text), &view) != nil || len(view.Messages) != 2 || view.Messages[0].Text != "at home" || view.Messages[1].Text != away {
		t.Fatal("same transcript and one delivery per message required")
	}
	var relayStats struct {
		Sent int `json:"bytes_sent"`
	}
	if json.Unmarshal([]byte(derp.ExpVar(false).String()), &relayStats) != nil || relayStats.Sent < len(away)*2 {
		t.Fatal("relay must carry the message in both directions")
	}
	phone.Close() // cold-start the mobile transport away from home
	call(offer.Trust, route, "/api/conversation"+q, token, "", 200)
	call(offer.Trust, route, "/api/conversation"+q, strings.Repeat("0", 64), "", http.StatusUnauthorized)
	if err := g.Revoke(); err != nil {
		t.Fatal(err)
	}
	call(offer.Trust, route, "/api/conversation"+q, token, "", http.StatusUnauthorized)
	wrongPin := "sha256/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	if _, err := phone.Request(origin, wrongPin, route, "/api/conversation"+q, token, "", ""); err == nil || err.Error() != "PIN_VALIDATION" {
		t.Fatalf("wrong authority on tunnel: %v", err)
	}
	if _, err := phone.Request("https://127.0.0.2:"+strings.Split(ln.Addr().String(), ":")[1], offer.Trust, route, "/api/conversation"+q, token, "", ""); err == nil || err.Error() != "PIN_VALIDATION" {
		t.Fatalf("wrong original host on tunnel: %v", err)
	}
}
