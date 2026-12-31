package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"azure-sql-proxy/internal/localtls"
	"azure-sql-proxy/internal/tds"
)

func listener(t *testing.T) net.Listener {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func fakeSQL(l net.Listener, cfg *tls.Config) error {
	raw, e := l.Accept()
	if e != nil {
		return e
	}
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(10 * time.Second))
	if _, e = tds.Message(raw, 18); e != nil {
		return e
	}
	if e = tds.Send(raw, 4, tds.Prelogin(3, true)); e != nil {
		return e
	}
	c, e := tds.Handshake(raw, cfg, true)
	if e != nil {
		return e
	}
	b, e := tds.Message(c, 16)
	if e != nil {
		return e
	}
	if !bytes.Contains(b, tds.Wide("dummy-token")) || tds.Authorize(b, "azure", "local-test") || binary.LittleEndian.Uint16(b[46:]) != 0 || binary.LittleEndian.Uint16(b[42:]) != 0 {
		return tds.ErrMalformed
	}
	ack := []byte{0xad, 12, 0, 1, 0x74, 0, 0, 4, 1, 'X', 0, 15, 0, 0, 0, 0xae, 2, 0, 0, 0, 0, 255}
	done := append([]byte{0xfd}, make([]byte, 12)...)
	if e = tds.Send(c, 4, append(ack, done...)); e != nil {
		return e
	}
	q, e := tds.Message(c, 1)
	if e != nil {
		return e
	}
	if !bytes.Contains(q, tds.Wide("SELECT 1")) {
		return tds.ErrMalformed
	}
	result := []byte{0x81, 1, 0, 0, 0, 0, 0, 0, 0, 0x38, 0, 0xd1, 1, 0, 0, 0}
	return tds.Send(c, 4, append(result, done...))
}

func TestJDBC(t *testing.T) {
	jar := os.Getenv("JDBC_JAR")
	if jar == "" {
		t.Skip("set JDBC_JAR")
	}
	t.Run("128 unit JDBC login", func(t *testing.T) { jdbcLogin(t, jar, "long-username") })
	t.Run("passwordless Entra", func(t *testing.T) { jdbcLogin(t, jar, "passwordless") })
	t.Run("plaintext loopback", func(t *testing.T) { jdbcLogin(t, jar, "plaintext") })
	t.Run("localhost without trust store", func(t *testing.T) { jdbcLogin(t, jar, "temporary") })
	t.Run("custom verified certificate", func(t *testing.T) { jdbcLogin(t, jar, "verified") })
}

func jdbcLogin(t *testing.T, jar string, mode string) {
	upstream, e := localtls.Config(true, "127.0.0.1", "", "")
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificates[0].Leaf)
	var javaArgs []string
	var crt, key string
	trust := "true"
	encrypt := "true"
	if mode == "plaintext" {
		encrypt, trust = "false", "false"
	}
	if mode == "verified" {
		dir := t.TempDir()
		files, err := localtls.GenerateFiles()
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			if err := os.WriteFile(dir+"/"+name, data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		crt, key = dir+"/server.pem", dir+"/server.key"
		store := dir + "/test.jks"
		if out, e := exec.Command("keytool", "-importcert", "-noprompt", "-file", dir+"/ca.pem", "-keystore", store, "-storepass", "changeit").CombinedOutput(); e != nil {
			t.Fatalf("%s", out)
		}
		javaArgs = []string{"-Djavax.net.ssl.trustStore=" + store, "-Djavax.net.ssl.trustStorePassword=changeit"}
		trust = "false"
	}
	local, e := localtls.Config(mode != "plaintext", "127.0.0.1", crt, key)
	if e != nil {
		t.Fatal(e)
	}
	front, back := listener(t), listener(t)
	p := Instance{Dial: &net.Dialer{}, Host: "localhost", Target: back.Addr().String(), Timeout: 10 * time.Second, Local: local, Roots: roots, Username: "azure", Password: "local-test", Auth: fakeToken{}}
	if mode == "passwordless" {
		p.Username, p.Password, p.Passwordless = "user@example.com", "", true
	}
	if mode == "long-username" {
		p.Username = strings.Repeat("x", 128-len("@example.com")) + "@example.com"
	}
	errs := make(chan error, 2)
	go func() { errs <- fakeSQL(back, upstream) }()
	go func() {
		c, e := front.Accept()
		if e == nil {
			e = p.serve(c)
		}
		errs <- e
	}()
	_, port, _ := net.SplitHostPort(front.Addr().String())

	javaArgs = append(javaArgs, "-cp", jar, "../../tests/Local.java", port, trust, encrypt, p.Username, p.Password)
	out, e := exec.Command("java", javaArgs...).CombinedOutput()
	t.Log(string(out))
	if e != nil {
		t.Error(e)
	}
	front.Close()
	back.Close()
	for range 2 {
		if e := <-errs; e != nil {
			t.Error(e)
		}
	}
}

type fakeToken struct{}

func (fakeToken) Token(context.Context) (string, error) { return "dummy-token", nil }
