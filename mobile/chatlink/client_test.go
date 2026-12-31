package chatlink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLANPreferenceAndSafeFailover(t *testing.T) {
	const origin, token = "https://192.168.1.3:8801", "device"
	var lanErr error
	var lanStatus int
	var sent bool
	var attempts []string
	responder := func(route string) *http.Client {
		return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			attempts = append(attempts, route)
			if r.URL.Host != "192.168.1.3:8801" || r.Header.Get("Origin") != origin || r.Header.Get("Authorization") != "Bearer "+token {
				t.Fatal("routing changed the logical host or credentials")
			}
			status := http.StatusOK
			if route == "lan" {
				if sent {
					httptrace.ContextClientTrace(r.Context()).GotConn(httptrace.GotConnInfo{})
				}
				if lanErr != nil {
					return nil, lanErr
				}
				if lanStatus != 0 {
					status = lanStatus
				}
			}
			if r.Method == http.MethodPost {
				b, err := io.ReadAll(r.Body)
				if err != nil || string(b) != "{}" {
					t.Fatal("missing request body")
				}
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		})}
	}
	c := &client{origin: origin, ctx: context.Background(), lan: responder("lan"), away: responder("tailcat")}
	call := func(routes string, status int) error {
		t.Helper()
		attempts = nil
		reply, err := c.request("/api/messages", token, "{}", "")
		if got := strings.Join(attempts, ","); got != routes {
			t.Fatalf("attempts %s, want %s", got, routes)
		}
		if status != 0 && (err != nil || reply.Status != status) {
			t.Fatalf("want %d, got %v, %v", status, reply, err)
		}
		return err
	}
	call("lan", 200)
	lanErr = errors.New("network down before TLS")
	call("lan,tailcat", 200)
	call("tailcat", 200)
	c.probeAfter = time.Now().Add(-time.Second)
	lanErr = nil
	call("lan", 200)
	lanErr = errPin
	if !errors.Is(call("lan", 0), errPin) {
		t.Fatal("pin failure must stop")
	}
	lanErr, lanStatus = nil, http.StatusUnauthorized
	call("lan", http.StatusUnauthorized)
	sent, lanErr = true, errors.New("response lost after delivery")
	if err := call("lan", 0); err == nil {
		t.Fatal("ambiguous POST delivery was replayed")
	}
}

type testStreamListener struct {
	mu       sync.Mutex
	statuses []int
	events   [][2]string
	closed   chan string
	onEvent  func()
}

func (l *testStreamListener) OnOpen(status int) {
	l.mu.Lock()
	l.statuses = append(l.statuses, status)
	l.mu.Unlock()
}
func (l *testStreamListener) OnEvent(event, data string) {
	l.mu.Lock()
	l.events = append(l.events, [2]string{event, data})
	cb := l.onEvent
	l.mu.Unlock()
	if cb != nil {
		cb()
	}
}
func (l *testStreamListener) OnClose(errMsg string) {
	l.closed <- errMsg
}

func TestOpenStreamSSEFailoverTimeoutAndClose(t *testing.T) {
	const origin, token = "https://192.168.1.3:8801", "device"
	oldTimeout := streamReadTimeout
	streamReadTimeout = 120 * time.Millisecond
	t.Cleanup(func() { streamReadTimeout = oldTimeout })

	// 1. LAN fails -> fails over to Tailcat, receives incremental SSE events, and closes cleanly on handle.Close().
	pr, pw := io.Pipe()
	var routes []string
	lan := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		routes = append(routes, "lan")
		return nil, errors.New("lan unreachable")
	})}
	away := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		routes = append(routes, "tailcat")
		if r.Header.Get("Accept") != "text/event-stream" || r.Header.Get("Origin") != origin || r.Header.Get("Authorization") != "Bearer "+token {
			t.Fatalf("unexpected SSE headers: %+v", r.Header)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
			Body:       pr,
		}, nil
	})}

	c := &client{origin: origin, ctx: context.Background(), lan: lan, away: away}
	eventCh := make(chan struct{}, 4)
	listener := &testStreamListener{
		closed:  make(chan string, 1),
		onEvent: func() { eventCh <- struct{}{} },
	}
	handle, err := c.openStream("/api/conversation/events?scope=thread&id=a&bot=a", token, listener)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.WriteString(pw, ": heartbeat\r\nevent: snapshot\r\ndata: {\"id\":\"a\"}\r\n\r\n")
		_, _ = io.WriteString(pw, "event: update\ndata: {\"reply_delta\":\"你好\"}\n\n")
	}()
	for range 2 {
		select {
		case <-eventCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for SSE event")
		}
	}
	if strings.Join(routes, ",") != "lan,tailcat" {
		t.Fatalf("routes = %v, want [lan tailcat]", routes)
	}
	listener.mu.Lock()
	if len(listener.statuses) != 1 || listener.statuses[0] != 200 {
		t.Fatalf("statuses = %v, want [200]", listener.statuses)
	}
	if len(listener.events) != 2 || listener.events[0][0] != "snapshot" || listener.events[1][1] != `{"reply_delta":"你好"}` {
		t.Fatalf("events = %+v", listener.events)
	}
	listener.mu.Unlock()

	handle.Close()
	select {
	case msg := <-listener.closed:
		if msg != "" {
			t.Fatalf("expected clean close, got %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handle.Close did not terminate stream")
	}
	_ = pw.Close()

	// 2. Pin validation error must fail immediately without failover.
	pinRoutes := []string{}
	cPin := &client{
		origin: origin,
		ctx:    context.Background(),
		lan: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			pinRoutes = append(pinRoutes, "lan")
			return nil, errPin
		})},
		away: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			pinRoutes = append(pinRoutes, "tailcat")
			return nil, errors.New("should not failover")
		})},
	}
	pinListener := &testStreamListener{closed: make(chan string, 1)}
	if _, err := cPin.openStream("/api/conversation/events?scope=thread&id=a&bot=a", token, pinListener); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-pinListener.closed:
		if msg != "PIN_VALIDATION" {
			t.Fatalf("pin error = %q, want PIN_VALIDATION", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pin error did not close stream")
	}
	if strings.Join(pinRoutes, ",") != "lan" {
		t.Fatalf("pin failure failed over: %v", pinRoutes)
	}

	// 3. Stalled stream exceeding streamReadTimeout closes with timeout error.
	prIdle, pwIdle := io.Pipe()
	defer pwIdle.Close()
	cIdle := &client{
		origin: origin,
		ctx:    context.Background(),
		lan: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       prIdle,
			}, nil
		})},
	}
	idleListener := &testStreamListener{closed: make(chan string, 1)}
	if _, err := cIdle.openStream("/api/conversation/events?scope=thread&id=a&bot=a", token, idleListener); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-idleListener.closed:
		if msg == "" {
			t.Fatal("expected timeout error message on stalled stream")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stalled stream did not time out")
	}
}
