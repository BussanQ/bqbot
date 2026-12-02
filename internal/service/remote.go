package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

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

func partnerProfile(bot store.Bot) (remote.PartnerProfile, string) {
	p := remote.PartnerProfile{Name: bot.Name, Avatar: bot.Avatar, Engine: bot.Engine, Model: bot.Model, Effort: bot.Effort, ApprovalMode: bot.ApprovalMode, Persona: bot.Persona}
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
		bot.Engine, bot.Model, bot.Effort, bot.ApprovalMode = p.Engine, p.Model, p.Effort, p.ApprovalMode
		settings, err := b.server.h.Store.EffectiveSettings()
		if err != nil {
			return err
		}
		return b.server.validateBot(*bot, settings)
	})
}

func (s *Server) remoteRoutes(mux *http.ServeMux) {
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
