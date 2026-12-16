package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"math/big"
	"net/http"
	"time"

	"bqbot/internal/computer"
	"bqbot/internal/store"
)

// A chat pairing alone never gives a device screen or input access. Only the
// desktop can issue a code, and a new code replaces the previous session.
type computerGrant struct {
	config   store.ComputerConfig
	digest   [32]byte
	expires  time.Time
	attempts int
	device   string
	ctx      context.Context
	cancel   context.CancelFunc
}

// ComputerCode creates a short-lived one-time code for the selected desktop.
func (g *Gateway) ComputerCode(cfg store.ComputerConfig) (string, error) {
	if cfg.Validate() != nil || !cfg.Enabled {
		return "", errors.New("请先配置并启用这台电脑")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(90000000))
	if err != nil {
		return "", err
	}
	code := new(big.Int).Add(n, big.NewInt(10000000)).String()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return "", http.ErrServerClosed
	}
	g.stopComputerLocked()
	g.control = &computerGrant{config: cfg, digest: sha256.Sum256([]byte(code)), expires: time.Now().Add(5 * time.Minute)}
	return code, nil
}

// RevokeComputer cancels pending and active access for a bot, or all access when id is empty.
func (g *Gateway) RevokeComputer(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.control != nil && (id == "" || g.control.config.BotID == id) {
		g.stopComputerLocked()
	}
}

func (g *Gateway) stopComputerLocked() {
	if g.control != nil && g.control.cancel != nil {
		g.control.cancel()
	}
	g.control = nil
}

func (g *Gateway) computerSession(key, bot, code string) *computerGrant {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := g.control
	if g.closed || g.sessions[key].Kind != "mobile" || c == nil || c.config.BotID != bot {
		return nil
	}
	if c.device == "" {
		if code == "" || !time.Now().Before(c.expires) {
			return nil
		}
		digest := sha256.Sum256([]byte(code))
		if subtle.ConstantTimeCompare(digest[:], c.digest[:]) != 1 {
			c.attempts++
			if c.attempts >= 5 {
				g.stopComputerLocked()
			}
			return nil
		}
		c.device = key
		c.digest = [32]byte{}
		c.ctx, c.cancel = context.WithTimeout(context.Background(), 30*time.Minute)
	}
	if c.device != key || c.ctx.Err() != nil {
		return nil
	}
	return c
}

type computerBackend interface {
	ControlComputer(context.Context, store.ComputerConfig, computer.Action) (computer.Result, error)
}

func (g *Gateway) computerAction(w http.ResponseWriter, r *http.Request, key string) {
	var input struct {
		BotID  string          `json:"bot_id"`
		Code   string          `json:"code,omitempty"`
		Action computer.Action `json:"action"`
	}
	if !decode(w, r, &input) {
		return
	}
	a := input.Action
	switch a.Kind {
	case "screenshot", "click", "scroll", "key", "type":
	default:
		reject(w, 400)
		return
	}
	if a.Validate() != nil || (input.Code != "" && a.Kind != "screenshot") {
		reject(w, 400)
		return
	}
	b, ok := g.backend.(computerBackend)
	if !ok {
		reject(w, 503)
		return
	}
	c := g.computerSession(key, input.BotID, input.Code)
	if c == nil {
		respond(w, 403, map[string]string{"error": "请在电脑上生成新的手机控制码，或检查输入的授权码。"})
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	stop := context.AfterFunc(r.Context(), cancel)
	defer stop()
	out, err := b.ControlComputer(ctx, c.config, a)
	if c.ctx.Err() != nil {
		reject(w, 403)
		return
	}
	if err != nil {
		respond(w, 502, map[string]string{"error": "电脑暂不可用，请检查桌面连接、驱动和权限。"})
		return
	}
	respond(w, 200, out)
}
