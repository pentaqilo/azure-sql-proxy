package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var dir string

func check(e error) {
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
func state() {
	dir = os.Getenv("AZSQL_PROXY_HOME")
	if dir == "" {
		d, e := os.UserConfigDir()
		check(e)
		dir = filepath.Join(d, "azure-sql-proxy")
	}
	check(os.MkdirAll(dir, 0700))
	s, e := os.Lstat(dir)
	check(e)
	if !s.IsDir() || !privateAccess(dir, s) {
		check(fmt.Errorf("private directory required: %s", dir))
	}
}
func write(name string, b []byte) {
	f, e := os.CreateTemp(dir, "tmp")
	check(e)
	_, e = f.Write(b)
	check(e)
	check(f.Close())
	check(os.Rename(f.Name(), dir+"/"+name))
}
func cert(action string) {
	_, e := os.Stat(dir + "/server.pem")
	if action == "rotate" || os.IsNotExist(e) && action == "init" {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(e)
		ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Azure SQL Proxy Local CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(2, 0, 0), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, MaxPathLenZero: true}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, NotBefore: ca.NotBefore, NotAfter: time.Now().AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		check(e)
		for name, c := range map[string]*x509.Certificate{"ca.pem": ca, "server.pem": leaf} {
			pub := &k.PublicKey
			if c == ca {
				pub = &key.PublicKey
			}
			b, e := x509.CreateCertificate(rand.Reader, c, ca, pub, key)
			check(e)
			write(name, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b}))
		}
		b, e := x509.MarshalECPrivateKey(k)
		check(e)
		write("server.key", pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: b}))
	} else {
		check(e)
	}
	if action == "export" {
		b, e := os.ReadFile(dir + "/ca.pem")
		check(e)
		os.Stdout.Write(b)
	} else if action == "status" {
		b, e := os.ReadFile(dir + "/server.pem")
		check(e)
		p, _ := pem.Decode(b)
		if p == nil {
			check(bad)
		}
		c, e := x509.ParseCertificate(p.Bytes)
		check(e)
		fmt.Println(dir, c.NotAfter)
	}
}
func secret(path string) string {
	if path == "" {
		path = dir + "/password"
		if _, e := os.Stat(path); os.IsNotExist(e) {
			b := make([]byte, 32)
			_, e = rand.Read(b)
			check(e)
			write("password", []byte(base64.RawURLEncoding.EncodeToString(b)))
		}
	}
	s, e := os.Lstat(path)
	check(e)
	if !s.Mode().IsRegular() || !privateAccess(path, s) {
		check(fmt.Errorf("expected 0600: %s", path))
	}
	b, e := os.ReadFile(path)
	check(e)
	v := strings.TrimRight(string(b), "\r\n")
	if v == "" {
		check(fmt.Errorf("empty password"))
	}
	return v
}

// Validate the automatically managed certificate against the CA clients trust.
func verifyLocalCertificate(pair tls.Certificate, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(data) {
		return fmt.Errorf("invalid local CA: %s", path)
	}
	_, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "localhost"})
	if err != nil {
		return fmt.Errorf("local certificate verification failed: %w. Run cert rotate and update client trust", err)
	}
	return nil
}
