package webgo

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	qrcode "github.com/skip2/go-qrcode"
)

type RemoteAction struct {
	Kind   string `json:"kind"`
	Origin string `json:"origin"`
	Proxy  bool   `json:"proxy,omitempty"`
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
	case "pair-workspace":
		offer, e := api.PairingOffer()
		if e != nil {
			return nil, e
		}
		if offer.Version != 1 || offer.Trust == "" {
			return nil, errors.New("请更新并重新启动本机 bqbot 服务，再生成配对二维码")
		}
		payload, e := json.Marshal(offer)
		if e != nil {
			return nil, e
		}
		png, e := qrcode.Encode(string(payload), qrcode.Medium, -6)
		if e != nil {
			return nil, e
		}
		v = map[string]string{"offer": string(payload), "code": offer.Code, "origin": offer.Origin, "qr": base64.StdEncoding.EncodeToString(png)}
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
