package webpage

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicPageReadsChineseWeatherAndKeepsSource(t *testing.T) {
	var calls int
	client := &http.Client{CheckRedirect: publicClient.CheckRedirect, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected request")
		}
		header := http.Header{}
		res := &http.Response{StatusCode: 200, Header: header, Request: r}
		if calls == 1 {
			res.StatusCode = 302
			header.Set("Location", "/forecast")
			header.Set("Set-Cookie", "browser_session=ignored")
			res.Body = http.NoBody
		} else {
			header.Set("Content-Type", "text/html; charset=gbk")
			res.Body = io.NopCloser(strings.NewReader("<title>\xb1\xb1\xbe\xa9</title><script>ignored script</script><p>12/3: 4 &amp; -1 C</p>"))
		}
		return res, nil
	})}
	got, err := read(context.Background(), client, "https://weather.example/today")
	if err != nil || calls != 2 || !strings.HasPrefix(got, "https://weather.example/forecast\n") || !strings.Contains(got, "北京") || !strings.Contains(got, "4 & -1 C") || strings.Contains(got, "ignored") {
		t.Fatalf("page: %q, %v", got, err)
	}
}

func TestPageConnectionsAndRedirectsRequirePublicAddresses(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "::ffff:192.168.1.1", "169.254.169.254", "100.64.0.1", "fe80::1", "fc00::1", "0.1.2.3", "2002:c0a8::1", "64:ff9b::1"} {
		ap := netip.AddrPortFrom(netip.MustParseAddr(ip), 443)
		if err := publicDialer.ControlContext(context.Background(), "tcp", ap.String(), nil); err == nil {
			t.Fatalf("connected to %s", ip)
		}
	}
	for _, ip := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		ap := netip.AddrPortFrom(netip.MustParseAddr(ip), 443)
		if err := publicDialer.ControlContext(context.Background(), "tcp", ap.String(), nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, address := range []string{"file:///etc/hosts", "https://user@weather.example", "http://127.0.0.1", "https://weather.example:444"} {
		u, err := url.Parse(address)
		if err != nil || publicClient.CheckRedirect(&http.Request{URL: u}, nil) == nil {
			t.Fatal(address)
		}
	}
}
