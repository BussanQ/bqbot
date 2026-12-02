// Package remote provides a deliberately limited, paired browser chat gateway.
package remote

import (
	"bqbot/web"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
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
	address         string
	certificatePath string
	pairTrust       string
	code            [32]byte
	expires         time.Time
	attempts        int
	sessions        map[[32]byte]time.Time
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
	return serveGateway(backend, origin, ln, nil, "", "system"), nil
}

func parseOrigin(origin string) (*url.URL, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(origin, "#") {
		return nil, errors.New("请输入完整的 HTTPS 地址，不含路径、账号或查询参数")
	}
	return u, nil
}

func serveGateway(backend Backend, origin string, ln net.Listener, config *tls.Config, certificatePath, pairTrust string) *Gateway {
	g := &Gateway{backend: backend, origin: origin, address: ln.Addr().String(), certificatePath: certificatePath, pairTrust: pairTrust, sessions: map[[32]byte]time.Time{}}
	g.server = &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	if config != nil {
		g.server.TLSConfig = config
		go g.server.ServeTLS(ln, "", "")
	} else {
		go g.server.Serve(ln)
	}
	return g
}
func (g *Gateway) Close() error { g.Revoke(); return g.server.Close() }
func (g *Gateway) Revoke() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sessions = map[[32]byte]time.Time{}
	g.expires = time.Time{}
}
func (g *Gateway) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	for key, expires := range g.sessions {
		if time.Now().After(expires) {
			delete(g.sessions, key)
		}
	}
	return State{Enabled: true, Origin: g.origin, Address: g.address, Devices: len(g.sessions), CertificatePath: g.certificatePath}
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
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		token = strings.TrimPrefix(auth, "Bearer ")
	} else if cookie, err := r.Cookie("bqbot_device"); err == nil {
		token = cookie.Value
	}
	if len(token) != 64 {
		reject(w, 401)
		return
	}
	key := sha256.Sum256([]byte(token))
	g.mu.Lock()
	expires, ok := g.sessions[key]
	if time.Now().After(expires) {
		delete(g.sessions, key)
		ok = false
	}
	g.mu.Unlock()
	if !ok {
		reject(w, 401)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		g.chatAPI(w, r)
		return
	}
	switch {
	case r.Method == "POST" && r.URL.Path == "/logout":
		g.mu.Lock()
		delete(g.sessions, key)
		g.mu.Unlock()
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
	g.sessions[sha256.Sum256([]byte(token))] = time.Now().Add(24 * time.Hour)
	g.expires = time.Time{}
	http.SetCookie(w, &http.Cookie{Name: "bqbot_device", Value: token, Path: "/", MaxAge: 86400, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
	if req.Native {
		respond(w, 200, map[string]string{"device_token": token})
		return
	}

	respond(w, 200, struct{}{})
}
