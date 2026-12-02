package webgo

import (
	"bqbot/internal/remote"
	"encoding/json"
	"errors"
	"github.com/egoist/mygo"
	"io"
	"os"
	"path/filepath"
)

type RemoteAction struct {
	Kind      string   `json:"kind"`
	Origin    string   `json:"origin"`
	Proxy     bool     `json:"proxy,omitempty"`
	BotIDs    []string `json:"bot_ids"`
	RoomIDs   []string `json:"room_ids,omitempty"`
	Threads   bool     `json:"threads,omitempty"`
	Providers bool     `json:"providers,omitempty"`
}

func (d *Desktop) Remote(r RemoteAction) (json.RawMessage, error) {
	d.mu.Lock()
	api := d.app.api
	closed := d.closed
	d.mu.Unlock()
	if closed {
		return nil, errors.New("desktop is closed")
	}
	var v any
	var err error
	switch r.Kind {
	case "state":
		v, err = api.RemoteState()
	case "enable":
		v, err = api.EnableRemoteAccess(r.Origin, r.Proxy)
	case "export-cert":
		state, e := api.RemoteState()
		if e != nil {
			return nil, e
		}
		if state.CertificatePath == "" {
			return nil, errors.New("请先开启局域网直连")
		}
		dest, e := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "导出局域网公开证书", DefaultPath: filepath.Base(state.CertificatePath)})
		if e != nil {
			return nil, e
		}
		if dest != "" {
			public, e := os.ReadFile(state.CertificatePath)
			if e != nil {
				return nil, e
			}
			v, err = savePickedFile(dest, func(w io.Writer) error { _, e := w.Write(public); return e })
		}
	case "disable":
		err = api.DisableRemote()
	case "pair":
		var code string
		code, err = api.PairDevice(remote.PairOptions{BotIDs: r.BotIDs, RoomIDs: r.RoomIDs, Threads: r.Threads, Providers: r.Providers})
		v = map[string]string{"code": code}
	case "revoke":
		err = api.RevokeRemote()
	default:
		return nil, errors.New("unknown remote action")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}
