// Package chatlink is the pinned HTTPS client embedded in the iOS and Android apps.
package chatlink

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tailscale/tailcat"
)

var errPin = errors.New("PIN_VALIDATION")

// Transport keeps the userspace connection alive between requests from one app.
type Transport struct {
	mu                 sync.Mutex
	origin, pin, route string
	current            *client
}

// Request sends a pinned gateway request using the credentials of this pairing.
func (t *Transport) Request(origin, pin, route, path, token, body, etag string) (*Reply, error) {
	c, err := t.getClient(origin, pin, route)
	if err != nil {
		return nil, err
	}
	return c.request(path, token, body, etag)
}

// StreamListener receives lifecycle callbacks and SSE frames from OpenStream.
type StreamListener interface {
	OnOpen(status int)
	OnEvent(event, data string)
	OnClose(errMsg string)
}

// StreamHandle cancels an active stream opened by OpenStream.
type StreamHandle struct {
	cancel context.CancelFunc
}

// Close stops the active stream and releases its underlying request.
func (h *StreamHandle) Close() {
	if h != nil && h.cancel != nil {
		h.cancel()
	}
}

// OpenStream opens a pinned server-sent events stream using LAN-first and Tailcat failover.
func (t *Transport) OpenStream(origin, pin, route, path, token string, listener StreamListener) (*StreamHandle, error) {
	if listener == nil {
		return nil, errors.New("缺少流监听器")
	}
	c, err := t.getClient(origin, pin, route)
	if err != nil {
		return nil, err
	}
	return c.openStream(path, token, listener)
}

func (t *Transport) getClient(origin, pin, route string) (*client, error) {
	t.mu.Lock()
	c := t.current
	if c == nil || origin != t.origin || pin != t.pin || route != t.route {
		next, err := newClient(origin, pin, route)
		if err != nil {
			t.mu.Unlock()
			return nil, err
		}
		t.origin, t.pin, t.route, t.current = origin, pin, route, next
		t.mu.Unlock()
		if c != nil {
			c.close()
		}
		c = next
	} else {
		t.mu.Unlock()
	}
	return c, nil
}

// Close releases the current pairing's sockets, for logout or app shutdown.
func (t *Transport) Close() {
	t.mu.Lock()
	old := t.current
	t.current = nil
	t.origin, t.pin, t.route = "", "", ""
	t.mu.Unlock()
	if old != nil {
		old.close()
	}
}

// A client is scoped to the original paired authority. Only the TCP route changes.
type client struct {
	origin string
	route  string
	lan    *http.Client
	away   *http.Client
	ctx    context.Context
	cancel context.CancelFunc

	mu         sync.Mutex
	probeAfter time.Time
	tunnelMu   sync.Mutex
	tunnel     *tailcat.Client
}

// Reply is an HTTP response from the paired host, on either route.
type Reply struct {
	Status int
	Text   string
	Etag   string
}

// newClient accepts the scanned pin and an optional Tailcat address received
// inside the authenticated LAN pairing response. No network I/O takes place here.
func newClient(origin, pin, route string) (*client, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || origin != "https://"+u.Host {
		return nil, errors.New("无效的主机地址")
	}
	hash, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(pin, "sha256/"))
	if err != nil || len(hash) != sha256.Size || !strings.HasPrefix(pin, "sha256/") {
		return nil, errPin
	}
	if route != "" {
		if len(route) > 4096 {
			return nil, errors.New("无效的跨网连接信息")
		}
		info, err := tailcat.ParseAddr(tailcat.Addr(route))
		if err != nil || info.ServerPublic.IsZero() || info.ServerDiscoPublic.IsZero() || info.PresharedKey.IsZero() {
			return nil, errors.New("无效的跨网连接信息")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &client{origin: origin, route: route, ctx: ctx, cancel: cancel}
	config := pinnedTLS(u.Hostname(), hash)
	lanTimeout := 2 * time.Second
	if route == "" {
		lanTimeout = 10 * time.Second
	}
	c.lan = c.httpClient(config, lanTimeout, func(ctx context.Context, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	})
	if route != "" {
		c.away = c.httpClient(config, 20*time.Second, c.dialTailcat)
	}
	return c, nil
}

func pinnedTLS(host string, pin []byte) *tls.Config {
	return &tls.Config{
		ServerName: host, MinVersion: tls.VersionTLS12,
		// The OS does not trust the host's private CA. VerifyConnection builds
		// a chain to ONLY the pinned authority and checks the original hostname,
		// server-auth EKU and validity before HTTP may write any credentials.
		InsecureSkipVerify: true,
		VerifyConnection: func(s tls.ConnectionState) error {
			chain := s.PeerCertificates
			if len(chain) < 2 {
				return errPin
			}
			ca := chain[len(chain)-1]
			hash := sha256.Sum256(ca.RawSubjectPublicKeyInfo)
			if !ca.IsCA || subtle.ConstantTimeCompare(pin, hash[:]) != 1 {
				return errPin
			}
			roots, intermediates := x509.NewCertPool(), x509.NewCertPool()
			roots.AddCert(ca)
			for _, cert := range chain[1 : len(chain)-1] {
				intermediates.AddCert(cert)
			}
			_, err := chain[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, DNSName: host})
			if err != nil {
				return errPin
			}
			return nil
		},
	}
}

func (c *client) httpClient(config *tls.Config, timeout time.Duration, dial func(context.Context, string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
			DialTLSContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, timeout)
				defer cancel()
				stop := context.AfterFunc(c.ctx, cancel)
				defer stop()
				conn, err := dial(ctx, addr)
				if err != nil {
					return nil, err
				}
				secured := tls.Client(conn, config)
				if err := secured.HandshakeContext(ctx); err != nil {
					conn.Close()
					return nil, err
				}
				return secured, nil
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (c *client) dialTailcat(ctx context.Context, _ string) (net.Conn, error) {
	c.tunnelMu.Lock()
	defer c.tunnelMu.Unlock()
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	if c.tunnel == nil {
		c.tunnel = &tailcat.Client{Server: tailcat.Addr(c.route), Logf: func(string, ...any) {}}
	}
	conn, err := c.tunnel.DialTCPPort(ctx, 443)
	if err != nil {
		// Re-bootstrap after a network change or a desktop restart.
		c.tunnel.Close()
		c.tunnel = nil
	}
	return conn, err
}

// Request issues at most one mutation to the gateway. A POST whose connection
// was acquired may already have arrived and must never be replayed on failover.
func (c *client) request(path, token, body, etag string) (*Reply, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.IsAbs() || (u.Path != "/pair" && u.Path != "/logout" && !strings.HasPrefix(u.Path, "/api/")) {
		return nil, errors.New("无效的配对请求")
	}
	ctx, cancel := context.WithTimeout(c.ctx, 60*time.Second)
	defer cancel()
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, c.origin+path, strings.NewReader(body))
	if err != nil {
		return nil, errors.New("无效的配对请求")
	}
	req.Header.Set("Origin", c.origin)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	canTunnel := c.away != nil && token != "" && u.Path != "/pair"
	c.mu.Lock()
	tryLAN := !canTunnel || !time.Now().Before(c.probeAfter)
	c.mu.Unlock()

	if tryLAN {
		var acquired atomic.Bool
		trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { acquired.Store(true) }}
		direct := req.Clone(httptrace.WithClientTrace(ctx, trace))
		// A sleeping Wi-Fi socket can look established on cellular. A fresh
		// bounded LAN handshake selects the route before writing a message.
		direct.Close = canTunnel
		reply, err := readReply(c.lan, direct)
		if err == nil || errors.Is(err, errPin) || !canTunnel {
			return reply, publicError(err)
		}
		c.mu.Lock()
		c.probeAfter = time.Now().Add(15 * time.Second)
		c.mu.Unlock()
		if method == http.MethodPost && acquired.Load() {
			return nil, errors.New("连接中断，请查看会话确认操作结果")
		}
		if req.GetBody != nil {
			req.Body, _ = req.GetBody()
		}
	}
	reply, err := readReply(c.away, req)
	if err != nil {
		c.mu.Lock()
		c.probeAfter = time.Time{}
		c.mu.Unlock()
	}
	return reply, publicError(err)
}

func readReply(client *http.Client, req *http.Request) (*Reply, error) {
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	return &Reply{Status: res.StatusCode, Text: string(data), Etag: res.Header.Get("ETag")}, nil
}

const maxStreamFrameBytes = 16 << 20

var streamReadTimeout = 35 * time.Second

func (c *client) openStream(path, token string, listener StreamListener) (*StreamHandle, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil || u.IsAbs() || !strings.HasPrefix(u.Path, "/api/") {
		return nil, errors.New("无效的配对请求")
	}
	if _, err := http.NewRequest(http.MethodGet, c.origin+path, nil); err != nil {
		return nil, errors.New("无效的配对请求")
	}
	ctx, cancel := context.WithCancel(c.ctx)
	go c.runStream(ctx, path, token, listener)
	return &StreamHandle{cancel: cancel}, nil
}

func (c *client) runStream(ctx context.Context, path, token string, listener StreamListener) {
	closeMsg := ""
	defer func() {
		listener.OnClose(closeMsg)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+path, nil)
	if err != nil {
		closeMsg = "无效的配对请求"
		return
	}
	req.Header.Set("Origin", c.origin)
	req.Header.Set("Accept", "text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	canTunnel := c.away != nil && token != ""
	c.mu.Lock()
	tryLAN := !canTunnel || !time.Now().Before(c.probeAfter)
	c.mu.Unlock()

	var res *http.Response
	var reqCancel context.CancelFunc
	if tryLAN {
		lanTimeout := 15 * time.Second
		if canTunnel {
			lanTimeout = 5 * time.Second
		}
		lanCtx, lanCancel := context.WithCancel(ctx)
		direct := req.Clone(lanCtx)
		direct.Close = canTunnel
		timer := time.AfterFunc(lanTimeout, lanCancel)
		res, err = c.lan.Do(direct)
		if !timer.Stop() && err == nil {
			res.Body.Close()
			res = nil
			err = context.DeadlineExceeded
		}
		if err == nil {
			reqCancel = lanCancel
		} else {
			lanCancel()
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, errPin) || !canTunnel {
				closeMsg = publicError(err).Error()
				return
			}
			c.mu.Lock()
			c.probeAfter = time.Now().Add(15 * time.Second)
			c.mu.Unlock()
		}
	}
	if res == nil {
		awayCtx, awayCancel := context.WithCancel(ctx)
		timer := time.AfterFunc(25*time.Second, awayCancel)
		res, err = c.away.Do(req.Clone(awayCtx))
		if !timer.Stop() && err == nil {
			res.Body.Close()
			res = nil
			err = context.DeadlineExceeded
		}
		if err != nil {
			awayCancel()
			if ctx.Err() != nil {
				return
			}
			c.mu.Lock()
			c.probeAfter = time.Time{}
			c.mu.Unlock()
			closeMsg = publicError(err).Error()
			return
		}
		reqCancel = awayCancel
	}
	defer reqCancel()
	defer res.Body.Close()
	stopClose := context.AfterFunc(ctx, func() { _ = res.Body.Close() })
	defer stopClose()

	if ctx.Err() != nil {
		return
	}
	listener.OnOpen(res.StatusCode)
	if res.StatusCode != http.StatusOK {
		return
	}
	if strings.ToLower(strings.TrimSpace(strings.Split(res.Header.Get("Content-Type"), ";")[0])) != "text/event-stream" {
		closeMsg = "无效的事件流响应"
		return
	}

	var timedOut atomic.Bool
	readTimer := time.AfterFunc(streamReadTimeout, func() {
		timedOut.Store(true)
		_ = res.Body.Close()
	})
	defer readTimer.Stop()

	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64<<10), maxStreamFrameBytes)
	eventName := ""
	var data []string
	size := 0
	dispatch := func() {
		if len(data) > 0 && ctx.Err() == nil {
			listener.OnEvent(eventName, strings.Join(data, "\n"))
		}
		eventName = ""
		data = nil
		size = 0
	}
	for scanner.Scan() {
		readTimer.Reset(streamReadTimeout)
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if line == "" {
			dispatch()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			eventName = value
		case "data":
			size += len(value) + 1
			if size > maxStreamFrameBytes {
				closeMsg = "事件流帧过大"
				return
			}
			data = append(data, value)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if timedOut.Load() {
		closeMsg = "连接超时"
		return
	}
	if err := scanner.Err(); err != nil {
		closeMsg = publicError(err).Error()
		return
	}
	closeMsg = "事件流已断开"
}

func publicError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errPin) {
		return errPin
	}
	// Tailcat addresses contain a secret. Do not pass transport errors to logs or the UI.
	return errors.New("无法连接到配对主机，请确认电脑在线并已开启远程访问")
}

// Close releases sockets and the userspace network stack.
func (c *client) close() {
	c.cancel()
	c.lan.CloseIdleConnections()
	if c.away != nil {
		c.away.CloseIdleConnections()
	}
	c.tunnelMu.Lock()
	defer c.tunnelMu.Unlock()
	if c.tunnel != nil {
		c.tunnel.Close()
		c.tunnel = nil
	}
}
