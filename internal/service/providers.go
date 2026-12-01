package service

import (
	"errors"
	"net/http"

	"bqbot/internal/store"
)

func (s *Server) providerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/engines/bqbot/providers", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.h.Store.Providers()
		result(w, v, err)
	})
	mux.HandleFunc("POST /v1/engines/bqbot/providers", func(w http.ResponseWriter, r *http.Request) {
		var change store.ProviderChange
		if !decode(w, r, &change) {
			return
		}
		v, err := s.h.Store.UpdateProvider(change)
		if errors.Is(err, store.ErrProviderInput) {
			err = invalid(err.Error())
		}
		if err == nil {
			s.modelCapabilities.Delete("bqbot")
		}
		result(w, v, err)
	})
}

func (c *Client) Providers() (v store.ProviderState, err error) {
	err = c.do("GET", "/v1/engines/bqbot/providers", nil, &v)
	return
}
func (c *Client) UpdateProvider(change store.ProviderChange) (v store.ProviderState, err error) {
	err = c.do("POST", "/v1/engines/bqbot/providers", change, &v)
	return
}
