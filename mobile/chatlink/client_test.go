package chatlink

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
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
