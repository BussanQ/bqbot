package remote

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

func lanRoots(t *testing.T, path string) *x509.CertPool {
	t.Helper()
	der, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil || !ca.IsCA {
		t.Fatalf("invalid CA: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return pool
}

func TestLANCertificateReuse(t *testing.T) {
	ip := netip.MustParseAddr("192.168.12.34")
	dir := t.TempDir()
	first, err := lanCertificate(dir, ip)
	if err != nil {
		t.Fatal(err)
	}
	roots := lanRoots(t, first.publicPath)
	second, err := lanCertificate(dir, ip)
	if err != nil {
		t.Fatal(err)
	}
	if first.pin == "" || first.pin != second.pin || len(second.cert.Certificate) != 2 {
		t.Fatal("the rotating server certificate must present the stable paired authority")
	}
	authority, err := x509.ParseCertificate(second.cert.Certificate[1])
	if err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256(authority.RawSubjectPublicKeyInfo)
	if second.pin != "sha256/"+base64.StdEncoding.EncodeToString(pin[:]) {
		t.Fatal("pairing pin does not identify the authority presented over TLS")
	}
	leaf, err := x509.ParseCertificate(second.cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: ip.String()}); err != nil {
		t.Fatal(err)
	}
	if err := leaf.VerifyHostname("192.168.12.35"); err == nil {
		t.Fatal("wrong IP accepted")
	}
}

func TestLANGatewayHTTPS(t *testing.T) {
	origins := LANOrigins()
	if len(origins) == 0 {
		t.Skip("no local private address")
	}
	u, err := url.Parse(origins[0])
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", net.JoinHostPort(u.Hostname(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()
	origin := "https://" + address
	g, err := ListenOrigin(&fakeBackend{}, origin, false, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	state := g.State()
	if state.Address != address || state.Origin != origin {
		t.Fatal(state)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: lanRoots(t, state.CertificatePath)}}, Timeout: 3 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	res, err := client.Get(origin + "/api/directory")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatal(res.StatusCode)
	}
	offer, err := g.PairingOffer()
	if err != nil {
		t.Fatal(err)
	}
	if offer.Origin != origin || offer.Version != 1 || !strings.HasPrefix(offer.Trust, "sha256/") {
		t.Fatal("missing LAN identity in pairing offer")
	}
	req, err := http.NewRequest("POST", origin+"/pair", strings.NewReader(`{"code":"`+offer.Code+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", origin)
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatal(res.StatusCode)
	}
}

func TestLANRejectsUnsafeAddress(t *testing.T) {
	for _, origin := range []string{"https://0.0.0.0:8801", "https://[::]:8801", "http://192.168.1.2:8801", "https://192.168.1.2:0"} {
		if g, err := ListenOrigin(&fakeBackend{}, origin, false, t.TempDir()); err == nil {
			g.Close()
			t.Fatal(origin)
		}
	}
}
