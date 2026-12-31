package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"bqbot/internal/computer"
	"bqbot/internal/harness"
	"bqbot/internal/remote"
	"bqbot/internal/store"
)

type remoteBackend struct {
	*Client
	server *Server
}

func (b remoteBackend) ConversationSnapshot(id string, room bool) (harness.Update, error) {
	return b.server.h.ConversationSnapshot(id, room)
}

func (b remoteBackend) Subscribe() (<-chan harness.Update, func()) {
	return b.server.h.Subscribe()
}

func partnerProfile(bot store.Bot) (remote.PartnerProfile, string) {
	p := remote.PartnerProfile{Name: bot.Name, Avatar: bot.Avatar, Engine: bot.Engine, Model: bot.Model, Effort: bot.Effort, Persona: bot.Persona}
	// Include the provider binding so an old editor cannot change a newly selected connection.
	data, _ := json.Marshal([]any{bot.ID, bot.Created, bot.ModelProvider, p})
	return p, fmt.Sprintf("%x", sha256.Sum256(data))
}

func (b remoteBackend) PartnerConfig(id string) (remote.PartnerConfig, error) {
	var cfg remote.PartnerConfig
	bot, err := b.server.h.Bot(id)
	if err != nil {
		return cfg, err
	}
	cfg.Profile, cfg.Revision = partnerProfile(bot)
	engines, err := b.Engines()
	if err != nil {
		return cfg, err
	}
	for _, e := range engines {
		cfg.Engines = append(cfg.Engines, remote.PartnerEngine{Name: e.Name, Available: e.Available, Models: e.Models})
	}
	return cfg, nil
}

func (b remoteBackend) SavePartnerConfig(id, revision string, p remote.PartnerProfile) error {
	return b.server.h.UpdateProfile(id, func(bot *store.Bot) error {
		_, current := partnerProfile(*bot)
		if revision != current {
			return errors.New("伙伴配置已更新，请重新打开后再保存。")
		}
		bot.Name, bot.Avatar, bot.Persona = p.Name, p.Avatar, p.Persona
		bot.Engine, bot.Model, bot.Effort = p.Engine, p.Model, p.Effort
		settings, err := b.server.h.Store.EffectiveSettings()
		if err != nil {
			return err
		}
		return b.server.validateBot(*bot, settings)
	})
}

// ControlComputer checks that the grant still describes this exact desktop.
func (b remoteBackend) ControlComputer(ctx context.Context, granted store.ComputerConfig, a computer.Action) (computer.Result, error) {
	h := b.server.h
	if _, err := h.Bot(granted.BotID); err != nil {
		return computer.Result{}, err
	}
	cfg, err := h.Store.Computer(granted.BotID)
	if err != nil || cfg != granted {
		return computer.Result{}, errors.New("电脑配置已更改")
	}
	return computer.ExecuteWithStore(ctx, cfg, a, h.Host, h.Store)
}

func (s *Server) revokePhoneControl(bot string) {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	if s.remote != nil {
		s.remote.RevokeComputer(bot)
	}
}

// PhoneControl issues a desktop-only grant, or revokes it with an empty bot ID.
func (c *Client) PhoneControl(bot string) (code string, err error) {
	err = c.do("POST", "/v1/remote/phone-control", map[string]string{"bot_id": bot}, &code)
	return
}

func (s *Server) remoteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/remote/phone-control", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			BotID string `json:"bot_id"`
		}
		if !decode(w, r, &req) {
			return
		}
		if req.BotID == "" {
			s.revokePhoneControl("")
			result(w, "", nil)
			return
		}
		s.computerMu.Lock()
		defer s.computerMu.Unlock()
		cfg, err := s.h.Store.Computer(req.BotID)
		if err != nil || !cfg.Enabled {
			fail(w, invalid("请先配置并启用这台电脑"))
			return
		}
		if cfg.Provider == "host" && cfg.URL == "" && !s.h.Host.Status().Running {
			fail(w, invalid("请先在「本机驱动与系统权限」中启动驱动"))
			return
		}
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		if s.remote == nil {
			fail(w, invalid("请先在设置中开启远程访问"))
			return
		}
		code, err := s.remote.ComputerCode(cfg)
		result(w, code, err)
	})
	mux.HandleFunc("GET /v1/remote", func(w http.ResponseWriter, r *http.Request) {
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		state := remote.State{}
		if s.remote != nil {
			state = s.remote.State()
		}
		if !state.Enabled {
			state.LANOrigins = remote.LANOrigins()
		}
		result(w, state, nil)
	})
	mux.HandleFunc("POST /v1/remote/enable", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Origin string `json:"origin"`
			Proxy  bool   `json:"proxy"`
		}
		if !decode(w, r, &req) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			fail(w, invalid("service is closed"))
			return
		}
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		if s.remote != nil {
			fail(w, invalid("disable the current gateway first"))
			return
		}
		g, err := remote.ListenOrigin(remoteBackend{NewClient(s.URL, s.Token), s}, req.Origin, req.Proxy, s.h.Store.RemoteTLSDir())
		if err != nil {
			fail(w, invalid(err.Error()))
			return
		}
		s.remote = g
		result(w, g.State(), nil)
	})
	mux.HandleFunc("POST /v1/remote/disable", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !decode(w, r, &req) {
			return
		}
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		var err error
		if s.remote != nil {
			err = s.remote.Close()
			s.remote = nil
		}
		result(w, struct{}{}, err)
	})
	mux.HandleFunc("POST /v1/remote/pair", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !decode(w, r, &req) {
			return
		}
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		if s.remote == nil {
			fail(w, invalid("remote access is disabled"))
			return
		}
		offer, err := s.remote.PairingOffer()
		result(w, offer, err)
	})
	mux.HandleFunc("POST /v1/remote/revoke", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !decode(w, r, &req) {
			return
		}
		s.remoteMu.Lock()
		defer s.remoteMu.Unlock()
		var err error
		if s.remote != nil {
			err = s.remote.Revoke()
		} else {
			err = remote.RevokeStoredDevices(s.h.Store.RemoteTLSDir())
		}
		result(w, struct{}{}, err)
	})
}
func (c *Client) RemoteState() (v remote.State, err error) {
	err = c.do("GET", "/v1/remote", nil, &v)
	return
}
func (c *Client) EnableRemote(origin string) (v remote.State, err error) {
	return c.EnableRemoteAccess(origin, false)
}

// EnableRemoteAccess optionally forces loopback forwarding for an existing HTTPS proxy.
func (c *Client) EnableRemoteAccess(origin string, proxy bool) (v remote.State, err error) {
	err = c.do("POST", "/v1/remote/enable", map[string]any{"origin": origin, "proxy": proxy}, &v)
	return
}
func (c *Client) DisableRemote() error { return c.do("POST", "/v1/remote/disable", struct{}{}, nil) }
func (c *Client) RevokeRemote() error  { return c.do("POST", "/v1/remote/revoke", struct{}{}, nil) }
func (c *Client) PairDevice() (string, error) {
	offer, err := c.PairingOffer()
	return offer.Code, err
}

func (c *Client) PairingOffer() (remote.PairingOffer, error) {
	var offer remote.PairingOffer
	err := c.do("POST", "/v1/remote/pair", struct{}{}, &offer)
	if err == nil && offer.Code == "" {
		err = errors.New("missing pairing code")
	}
	return offer, err
}
