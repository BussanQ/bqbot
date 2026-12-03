// Package webpage reads public pages without using a browser profile.
package webpage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

var ipv6Internet = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.Is6() && !ipv6Internet.Contains(ip) {
		return false
	}
	for _, network := range reserved {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}

func checkURL(u *url.URL) error {
	if u == nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") ||
		(u.Port() != "" && !(u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80")) {
		return errors.New("请输入公开网页的 HTTP 或 HTTPS 地址")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicIP(ip) {
		return errors.New("公开网页工具仅连接公网地址")
	}
	return nil
}

// The dialer checks the resolved address of each actual socket, including
// redirects and fallback addresses. The request's original TLS name is intact.
var publicDialer = &net.Dialer{Timeout: 6 * time.Second, ControlContext: func(_ context.Context, _, addr string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(addr)
	if err != nil || !publicIP(peer.Addr()) {
		return errors.New("公开网页工具仅连接公网地址")
	}
	return nil
}}

var publicClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{DialContext: publicDialer.DialContext, TLSHandshakeTimeout: 6 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 64 << 10, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("网页重定向次数过多")
		}
		return checkURL(req.URL)
	},
}

// Read returns the final source URL and readable text of an HTML, text or JSON page.
func Read(ctx context.Context, address string) (string, error) {
	return read(ctx, publicClient, address)
}

func read(ctx context.Context, client *http.Client, address string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", errors.New("网页地址无效")
	}
	if err := checkURL(req.URL); err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/html, application/xhtml+xml, text/plain, application/json")
	req.Header.Set("User-Agent", "bqbot/1.0 (public page reader)")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("网页返回 HTTP %d", resp.StatusCode)
	}
	const maxBody = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxBody {
		return "", errors.New("网页超过 2 MiB")
	}
	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	media, _, _ := mime.ParseMediaType(contentType)
	var body io.Reader = bytes.NewReader(data)
	if !utf8.Valid(data) {
		body, err = charset.NewReader(body, contentType)
		if err != nil {
			return "", err
		}
	}
	var text string
	switch media {
	case "text/html", "application/xhtml+xml":
		doc, err := html.Parse(body)
		if err != nil {
			return "", err
		}
		var out strings.Builder
		pageText(doc, &out)
		text = out.String()
	case "application/json", "text/plain", "text/csv":
		b, err := io.ReadAll(body)
		if err != nil {
			return "", err
		}
		text = string(b)
	default:
		return "", errors.New("该地址未返回网页或文本")
	}
	runes := []rune(strings.TrimSpace(text))
	if len(runes) == 0 {
		return "", errors.New("网页没有可读取的正文")
	}
	if len(runes) > 24000 {
		runes = append(runes[:24000], '…')
	}
	return resp.Request.URL.String() + "\n\n" + string(runes), nil
}

func pageText(n *html.Node, out *strings.Builder) {
	if n.Type == html.TextNode {
		if s := strings.Join(strings.Fields(n.Data), " "); s != "" {
			out.WriteString(s)
			out.WriteByte(' ')
		}
		return
	}
	if n.Type == html.ElementNode {
		switch n.Data {
		case "script", "style", "template", "svg", "iframe":
			return
		case "br", "p", "li", "div", "tr", "h1", "h2", "h3", "title":
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		pageText(child, out)
	}
}
