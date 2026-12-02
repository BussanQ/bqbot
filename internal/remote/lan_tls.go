package remote

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type lanIdentity struct {
	cert       tls.Certificate
	publicPath string
	pin        string
}

// Each address has a dedicated trust anchor. Only the public DER certificate
// is exported to devices. The leaf key lives in memory for this listener.
func lanCertificate(dir string, ip netip.Addr) (lanIdentity, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return lanIdentity{}, err
	}
	prefix := filepath.Join(dir, "bqbot-"+strings.ReplaceAll(ip.String(), ":", "_"))
	path := prefix + "-authority.pem"
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		bundle, err := newLANAuthority(ip)
		if err != nil {
			return lanIdentity{}, err
		}
		if err = publishCertFile(path, bundle); err != nil {
			return lanIdentity{}, err
		}
		data, err = os.ReadFile(path)
		if err != nil {
			return lanIdentity{}, err
		}
	} else if err != nil {
		return lanIdentity{}, err
	}
	authority, err := tls.X509KeyPair(data, data)
	if err != nil {
		return lanIdentity{}, err
	}
	ca, err := x509.ParseCertificate(authority.Certificate[0])
	if err != nil {
		return lanIdentity{}, err
	}
	now := time.Now()
	if !ca.IsCA || !now.Before(ca.NotAfter) || now.Before(ca.NotBefore) {
		return lanIdentity{}, errors.New("局域网根证书已失效，请检查系统时间或重新配置本机证书")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return lanIdentity{}, err
	}
	expiry := now.AddDate(0, 6, 0)
	if ca.NotAfter.Before(expiry) {
		expiry = ca.NotAfter
	}
	leaf := &x509.Certificate{Subject: pkix.Name{CommonName: "bqbot " + ip.String()}, IPAddresses: []net.IP{ip.AsSlice()}, NotBefore: now.Add(-5 * time.Minute), NotAfter: expiry, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, authority.PrivateKey)
	if err != nil {
		return lanIdentity{}, err
	}
	publicPath := prefix + ".cer"
	if err := publishCertFile(publicPath, ca.Raw); err != nil {
		return lanIdentity{}, err
	}
	public, err := os.ReadFile(publicPath)
	if err != nil {
		return lanIdentity{}, err
	}
	if !bytes.Equal(public, ca.Raw) {
		return lanIdentity{}, errors.New("导出的根证书与主机证书不匹配，请移走旧的 .cer 文件再试")
	}
	// Send the authority with the rotating leaf so phones can verify the scanned
	// public-key pin and build a chain without installing a system trust profile.
	hash := sha256.Sum256(ca.RawSubjectPublicKeyInfo)
	return lanIdentity{
		cert:       tls.Certificate{Certificate: [][]byte{der, ca.Raw}, PrivateKey: key},
		publicPath: publicPath,
		pin:        "sha256/" + base64.StdEncoding.EncodeToString(hash[:]),
	}, nil
}

func newLANAuthority(ip netip.Addr) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ca := &x509.Certificate{
		Subject:   pkix.Name{CommonName: "bqbot LAN " + ip.String()},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(10, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true, ExcludedDNSDomains: []string{""},
		PermittedIPRanges: []*net.IPNet{{IP: ip.AsSlice(), Mask: net.CIDRMask(ip.BitLen(), ip.BitLen())}},
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(bundle, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: private})...), nil
}

// Publish complete files exclusively, including when two services initialize
// the same address concurrently. CreateTemp makes both files owner-only.
func publishCertFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".lan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Link(f.Name(), path); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
