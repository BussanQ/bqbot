// Package remote provides a deliberately limited, paired browser chat gateway.
package remote

import (
	"bqbot/web"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/store"
)

type Backend interface {
	Bots() ([]store.Bot, error)
	Transcript(string) ([]store.Message, error)
	Send(string, string, []driver.Attachment, string) (store.Message, error)
}

// Gateway serves paired clients. The local service token stays on the host.
type Gateway struct {
	mu              sync.Mutex
	backend         Backend
	origin          string
	server          *http.Server
	tunnel          *gatewayTunnel
	address         string
	certificatePath string
	pairTrust       string
	code            [32]byte
	expires         time.Time
	attempts        int
	closed          bool
	sessionDir      string
	sessions        map[string]deviceGrant
	streams         map[string]map[*sseStream]struct{}
	control         *computerGrant
}

type sseStream struct {
	cancel context.CancelFunc
}
type State struct {
	Enabled         bool     `json:"enabled"`
	Origin          string   `json:"origin,omitempty"`
	Address         string   `json:"address,omitempty"`
	Devices         int      `json:"devices"`
	CertificatePath string   `json:"certificate_path,omitempty"`
	LANOrigins      []string `json:"lan_origins,omitempty"`
}

func Listen(backend Backend, address, origin string) (*Gateway, error) {
	return listenProxy(backend, address, origin, "")
}

func listenProxy(backend Backend, address, origin, sessionDir string) (*Gateway, error) {
	if _, err := parseOrigin(origin); err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("remote gateway must listen on a literal loopback address")
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	return serveGateway(backend, origin, ln, nil, "", "system", sessionDir)
}

func parseOrigin(origin string) (*url.URL, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(origin, "#") {
		return nil, errors.New("请输入完整的 HTTPS 地址，不含路径、账号或查询参数")
	}
	return u, nil
}

func chatHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
}

func serveGateway(backend Backend, origin string, ln net.Listener, config *tls.Config, certificatePath, pairTrust, sessionDir string) (*Gateway, error) {
	g := &Gateway{backend: backend, origin: origin, address: ln.Addr().String(), certificatePath: certificatePath, pairTrust: pairTrust, sessionDir: sessionDir, sessions: map[string]deviceGrant{}, streams: map[string]map[*sseStream]struct{}{}}
	if err := g.loadSessions(); err != nil {
		ln.Close()
		return nil, err
	}
	g.server = chatHTTPServer(g)
	if config != nil {
		k, err := tunnelIdentity(sessionDir, origin)
		if err != nil {
			ln.Close()
			return nil, err
		}
		g.startTunnel(k, config.Clone())
		g.server.TLSConfig = config
		go g.server.ServeTLS(ln, "", "")
	} else {
		go g.server.Serve(ln)
	}
	return g, nil
}
func (g *Gateway) Close() error {
	g.mu.Lock()
	g.closed = true
	g.stopComputerLocked()
	g.expires = time.Time{}
	cancels := g.takeAllStreamsLocked()
	g.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	err := g.server.Close()
	if g.tunnel != nil {
		g.tunnel.close()
	}
	return err
}
func (g *Gateway) Revoke() error {
	g.mu.Lock()
	if err := RevokeStoredDevices(g.sessionDir); err != nil {
		g.mu.Unlock()
		return err
	}
	clear(g.sessions)
	g.stopComputerLocked()
	g.expires = time.Time{}
	cancels := g.takeAllStreamsLocked()
	g.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	return nil
}

const maxStreamsPerDevice = 16

func (g *Gateway) registerStream(deviceKey string, cancel context.CancelFunc) (func(), int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil, http.StatusUnauthorized
	}
	grant, ok := g.sessions[deviceKey]
	if !ok || grant.expired(time.Now()) {
		return nil, http.StatusUnauthorized
	}
	set := g.streams[deviceKey]
	if len(set) >= maxStreamsPerDevice {
		return nil, http.StatusTooManyRequests
	}
	if set == nil {
		set = map[*sseStream]struct{}{}
		g.streams[deviceKey] = set
	}
	entry := &sseStream{cancel: cancel}
	set[entry] = struct{}{}
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if cur := g.streams[deviceKey]; cur != nil {
			delete(cur, entry)
			if len(cur) == 0 {
				delete(g.streams, deviceKey)
			}
		}
	}, 0
}

func (g *Gateway) sessionActive(deviceKey string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	grant, ok := g.sessions[deviceKey]
	return ok && !grant.expired(time.Now())
}

func (g *Gateway) takeDeviceStreamsLocked(deviceKey string) []context.CancelFunc {
	set := g.streams[deviceKey]
	if len(set) == 0 {
		return nil
	}
	cancels := make([]context.CancelFunc, 0, len(set))
	for s := range set {
		cancels = append(cancels, s.cancel)
	}
	delete(g.streams, deviceKey)
	return cancels
}

func (g *Gateway) takeAllStreamsLocked() []context.CancelFunc {
	var cancels []context.CancelFunc
	for key, set := range g.streams {
		for s := range set {
			cancels = append(cancels, s.cancel)
		}
		delete(g.streams, key)
	}
	return cancels
}
func (g *Gateway) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	devices := 0
	now := time.Now()
	for key, grant := range g.sessions {
		if grant.expired(now) {
			delete(g.sessions, key)
		} else if grant.Origin == g.origin && grant.Trust == g.pairTrust {
			devices++
		}
	}
	return State{Enabled: true, Origin: g.origin, Address: g.address, Devices: devices, CertificatePath: g.certificatePath}
}

// PairingOffer is transferred out of band from the desktop to the phone.
// Trust is the LAN authority SPKI pin or "system" for an HTTPS reverse proxy.
type PairingOffer struct {
	Version int    `json:"bqbot_pair"`
	Origin  string `json:"origin"`
	Code    string `json:"code"`
	Trust   string `json:"trust"`
}

func (g *Gateway) PairingOffer() (PairingOffer, error) {
	code, err := g.PairCode()
	if err != nil {
		return PairingOffer{}, err
	}
	return PairingOffer{Version: 1, Origin: g.origin, Code: code, Trust: g.pairTrust}, nil
}

// PairCode creates a five-minute, single-use code for the chat workspace.
func (g *Gateway) PairCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(9000000000))
	if err != nil {
		return "", err
	}
	code := new(big.Int).Add(n, big.NewInt(1000000000)).String()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return "", http.ErrServerClosed
	}
	g.code = sha256.Sum256([]byte(code))
	g.expires = time.Now().Add(5 * time.Minute)
	g.attempts = 0
	return code, nil
}

func hasBot(b Backend, id string) (bool, error) {
	bots, err := b.Bots()
	return slices.ContainsFunc(bots, func(bot store.Bot) bool { return bot.ID == id }), err
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func reject(w http.ResponseWriter, status int) {
	respond(w, status, map[string]string{"error": http.StatusText(status)})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 64<<10)
}
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		reject(w, 415)
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		reject(w, 400)
		return false
	}
	return true
}
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if "https://"+r.Host != g.origin {
		reject(w, 403)
		return
	}
	if origin := r.Header.Get("Origin"); (origin != "" && origin != g.origin) || (r.Method != "GET" && origin != g.origin) {
		reject(w, 403)
		return
	}
	if r.Method == "GET" || r.Method == "HEAD" {
		asset := strings.TrimPrefix(r.URL.Path, "/")
		if asset == "" {
			asset = "index.html"
		}
		if fs.ValidPath(asset) && (path.Ext(asset) != "" || strings.HasPrefix(asset, "vendor/")) {
			if info, err := fs.Stat(web.Assets, asset); err == nil && info.Mode().IsRegular() {
				if asset == "index.html" {
					data, _ := web.Assets.ReadFile(asset)
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					if r.Method == "GET" {
						io.WriteString(w, strings.Replace(string(data), "connect-src 'none'", "connect-src 'self'", 1))
					}
				} else {
					http.ServeFileFS(w, r, web.Assets, asset)
				}
				return
			}
		}
	}
	if r.Method == "POST" && r.URL.Path == "/pair" {
		g.pair(w, r)
		return
	}
	var token string
	auth := r.Header.Get("Authorization")
	bearer := strings.HasPrefix(auth, "Bearer ")
	if bearer {
		token = strings.TrimPrefix(auth, "Bearer ")
	} else if cookie, err := r.Cookie("bqbot_device"); err == nil {
		token = cookie.Value
	}
	if len(token) != 64 {
		reject(w, 401)
		return
	}
	key := deviceDigest(token)
	ok, err := g.authorizeDevice(key, bearer)
	if err != nil {
		reject(w, 500)
		return
	}
	if !ok {
		reject(w, 401)
		return
	}
	if r.URL.Path == "/api/mobile-route" && r.Method == http.MethodGet && bearer && g.tunnel != nil {
		respond(w, http.StatusOK, map[string]string{"tailcat": g.tunnel.address})
		return
	}
	if r.URL.Path == "/api/computer-action" && r.Method == http.MethodPost {
		if !bearer {
			reject(w, 403)
			return
		}
		g.computerAction(w, r, key)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		g.chatAPI(w, r, key)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/logout":
		g.mu.Lock()
		if g.closed {
			g.mu.Unlock()
			reject(w, 503)
			return
		}
		next := maps.Clone(g.sessions)
		delete(next, key)
		if err := g.saveSessions(next); err != nil {
			g.mu.Unlock()
			reject(w, 500)
			return
		}
		g.sessions = next
		if g.control != nil && g.control.device == key {
			g.stopComputerLocked()
		}
		cancels := g.takeDeviceStreamsLocked(key)
		g.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
		http.SetCookie(w, &http.Cookie{Name: "bqbot_device", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
		respond(w, 200, struct{}{})
	case r.Method == "GET" && r.URL.Path == "/bots":
		bots, err := g.backend.Bots()
		if err != nil {
			reject(w, 502)
			return
		}
		out := []map[string]string{}
		for _, b := range bots {
			out = append(out, map[string]string{"id": b.ID, "name": b.Name})
		}
		respond(w, 200, out)
	case r.Method == "GET" && r.URL.Path == "/transcript":
		id := r.URL.Query().Get("bot")
		allowed, err := hasBot(g.backend, id)
		if err != nil {
			reject(w, 502)
			return
		}
		if !allowed {
			reject(w, 403)
			return
		}
		msgs, err := g.backend.Transcript(id)
		if err != nil {
			reject(w, 502)
			return
		}
		if len(msgs) > 200 {
			msgs = msgs[len(msgs)-200:]
		}
		out := []map[string]string{}
		for _, m := range msgs {
			out = append(out, map[string]string{"role": m.Role, "text": m.Text})
		}
		respond(w, 200, out)
	case r.Method == "POST" && r.URL.Path == "/send":
		var req struct {
			Bot  string `json:"bot"`
			Text string `json:"text"`
		}
		if !decode(w, r, &req) {
			return
		}
		allowed, err := hasBot(g.backend, req.Bot)
		if err != nil {
			reject(w, 502)
			return
		}
		if !allowed {
			reject(w, 403)
			return
		}
		if strings.TrimSpace(req.Text) == "" {
			reject(w, 400)
			return
		}
		msg, err := g.backend.Send(req.Bot, req.Text, nil, "")
		if err != nil {
			reject(w, 502)
			return
		}
		respond(w, 202, map[string]string{"id": msg.ID})
	default:
		reject(w, 404)
	}
}
func (g *Gateway) pair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code   string `json:"code"`
		Native bool   `json:"native,omitempty"`
	}
	if !decode(w, r, &req) {
		return
	}
	hash := sha256.Sum256([]byte(req.Code))
	g.mu.Lock()
	defer g.mu.Unlock()
	if time.Now().After(g.expires) || g.attempts >= 5 {
		reject(w, 401)
		return
	}
	g.attempts++
	if subtle.ConstantTimeCompare(hash[:], g.code[:]) != 1 {
		reject(w, 401)
		return
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		reject(w, 500)
		return
	}
	token := hex.EncodeToString(secret[:])
	next := maps.Clone(g.sessions)
	now := time.Now()
	maps.DeleteFunc(next, func(_ string, d deviceGrant) bool { return d.expired(now) })
	grant := deviceGrant{Origin: g.origin, Trust: g.pairTrust, Kind: "mobile"}
	if !req.Native {
		grant.Kind = "browser"
		grant.Expires = now.Add(24 * time.Hour)
	}
	next[deviceDigest(token)] = grant
	if err := g.saveSessions(next); err != nil {
		reject(w, 500)
		return
	}
	g.sessions = next
	g.expires = time.Time{}
	if req.Native {
		paired := map[string]string{"device_token": token}
		if g.tunnel != nil {
			paired["tailcat"] = g.tunnel.address
		}
		respond(w, 200, paired)
		return
	}

	http.SetCookie(w, &http.Cookie{Name: "bqbot_device", Value: token, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	respond(w, 200, struct{}{})
}

func deviceDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
