// Tailcat carries the existing pinned HTTPS protocol over one userspace TCP port.
package remote

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tailscale/tailcat"
)

type gatewayTunnel struct {
	address string // includes the WireGuard PSK; only disclose to a paired native device
	cancel  context.CancelFunc
	server  *http.Server
	done    chan struct{}
}

func tunnelKeyPath(dir, origin string) string {
	id := sha256.Sum256([]byte(origin))
	return filepath.Join(dir, fmt.Sprintf("tailcat-%x.json", id[:12]))
}

// Choose a region once. The phone can receive the permanent address even if
// the relay map is temporarily unreachable when the user pairs on the LAN.
func tunnelIdentity(dir, origin string) (*tailcat.PrivateKey, error) {
	path := tunnelKeyPath(dir, origin)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		k := tailcat.NewPrivateKey()
		region := tailcat.ConnInfo{RegionID: -1}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := region.Expand(ctx, tailcat.ExpandForServer)
		cancel()
		if err == nil && len(region.Region) > 0 {
			k.Public.RegionID = region.Region[0].RegionID
		} else {
			// Published Tailcat bootstrap region (New York). Keep it on
			// subsequent starts so phones already away from home can reconnect.
			k.Public.RegionID = 301
		}
		record, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		if err := publishCertFile(path, record); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	var k tailcat.PrivateKey
	if json.Unmarshal(data, &k) != nil || k.Private.IsZero() || k.Public.PresharedKey.IsZero() ||
		k.Public.RegionID <= 0 || k.Public.ServerPublic.NodePublic != k.Private.Public() ||
		k.Public.ServerDiscoPublic != tailcat.DiscoPublicForNode(k.Private) {
		return nil, errors.New("跨网连接的主机密钥无效")
	}
	return &k, nil
}

func (g *Gateway) startTunnel(k *tailcat.PrivateKey, config *tls.Config) {
	ctx, cancel := context.WithCancel(context.Background())
	t := &gatewayTunnel{
		address: string(k.Public.Addr()), cancel: cancel, done: make(chan struct{}),
		server: chatHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Initial pairing stays on LAN. Never forward arbitrary ports,
			// local service endpoints or requests authenticated by browser cookies.
			if (!strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/logout") ||
				!strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				reject(w, http.StatusUnauthorized)
				return
			}
			g.ServeHTTP(w, r)
		})),
	}
	g.tunnel = t
	go func() {
		defer close(t.done)
		delay := time.Second
		for ctx.Err() == nil {
			s := &tailcat.Server{Key: k.Private, PresharedKey: k.Public.PresharedKey, RegionID: k.Public.RegionID, Logf: func(string, ...any) {}}
			if len(k.Public.Region) == 1 {
				s.Region = k.Public.Region[0]
			}
			ln, err := s.Listen(ctx, "tcp", ":443")
			if err == nil {
				_ = t.server.Serve(tls.NewListener(ln, config))
			}
			_ = s.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
				delay = min(30*time.Second, delay*2)
			}
		}
	}()
}

func (t *gatewayTunnel) close() {
	t.cancel()
	_ = t.server.Close()
	<-t.done
}
