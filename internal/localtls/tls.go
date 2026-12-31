package localtls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"time"
)

// A fresh, self-signed leaf is sufficient for the local TDS TLS handshake.
// No CA, key file or trust-store changes are needed.
func TemporaryCertificate() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	leaf := &x509.Certificate{
		Subject:      pkix.Name{CommonName: "localhost"},
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		NotBefore:    now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: parsed}, nil
}

func Config(enabled bool, address, crt, key string) (*tls.Config, error) {
	if !enabled {
		if !net.ParseIP(address).IsLoopback() {
			return nil, fmt.Errorf("--local-tls=off requires a loopback IP such as 127.0.0.1 or ::1")
		}
		if crt != "" || key != "" {
			return nil, fmt.Errorf("cannot combine --local-tls=off with TLS files")
		}
		return nil, nil
	}
	var pair tls.Certificate
	var err error
	switch {
	case crt == "" && key == "":
		pair, err = TemporaryCertificate()
	case crt == "" || key == "":
		return nil, fmt.Errorf("supply both --tls-cert and --tls-key")
	default:
		pair, err = tls.LoadX509KeyPair(crt, key)
	}
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}, nil
}
