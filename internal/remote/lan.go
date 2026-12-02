package remote

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// LANOrigins lists private addresses on local interfaces for the desktop picker.
func LANOrigins() []string {
	addrs, _ := net.InterfaceAddrs()
	var origins []string
	for _, a := range addrs {
		prefix, err := netip.ParsePrefix(a.String())
		if err != nil {
			continue
		}
		ip := prefix.Addr().Unmap()
		if ip.IsPrivate() {
			origins = append(origins, "https://"+net.JoinHostPort(ip.String(), "8801"))
		}
	}
	slices.Sort(origins)
	return slices.Compact(origins)
}

// ListenOrigin enables direct TLS on a local private IP or a loopback proxy upstream.
func ListenOrigin(backend Backend, origin string, proxy bool, certDir string) (*Gateway, error) {
	u, err := parseOrigin(origin)
	if err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if proxy || err != nil {
		return listenProxy(backend, "127.0.0.1:8801", origin, certDir)
	}
	if !ip.IsPrivate() || ip.Zone() != "" || ip.Is4In6() {
		return nil, errors.New("局域网直连需要本机的私有 IP 地址；使用反向代理时请选择代理模式")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, errors.New("端口必须介于 1 和 65535 之间")
	}
	if !slices.Contains(LANOrigins(), "https://"+net.JoinHostPort(ip.String(), "8801")) {
		return nil, fmt.Errorf("%s 未配置在本机网卡上，请选择本机的局域网地址", ip)
	}
	address := net.JoinHostPort(ip.String(), port)
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("监听 %s 失败：%w", address, err)
	}
	identity, err := lanCertificate(certDir, ip)
	if err != nil {
		ln.Close()
		return nil, err
	}
	// Browsers omit the default HTTPS port in Host and Origin.
	if n == 443 {
		origin = "https://" + strings.TrimSuffix(address, ":"+port)
	} else {
		origin = "https://" + address
	}
	return serveGateway(backend, origin, ln, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{identity.cert}}, identity.publicPath, identity.pin, certDir)
}
