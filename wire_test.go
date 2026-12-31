package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestFragment(t *testing.T) {
	b := bytes.Repeat([]byte{1, 2, 3}, 40000)
	var buf bytes.Buffer
	if send(&buf, 16, b) != nil {
		t.Fatal()
	}
	got, e := message(&buf, 16)
	if e != nil || !bytes.Equal(got, b) {
		t.Fatal(e)
	}
	if option(prelogin(3, true), 6) != 1 || option(prelogin(1, false), 1) != 1 {
		t.Fatal()
	}
}
func TestRedirect(t *testing.T) {
	if _, _, e := response([]byte{0xe3, 1, 0, 20}, true); e == nil {
		t.Fatal()
	}
}
func FuzzLogin(f *testing.F) {
	f.Add(make([]byte, 94))
	f.Fuzz(func(t *testing.T, b []byte) {
		authorize(b, "azure", "secret")
		option(b, 1)
		response(b, true)
		if len(b) >= 94 {
			le.PutUint32(b, uint32(len(b)))
			b[7] = 0x74
			login(b, "localhost", "fake", true)
		}
	})
}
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
	if _, e = message(raw, 18); e != nil {
		return e
	}
	if e = send(raw, 4, prelogin(3, true)); e != nil {
		return e
	}
	c, e := handshake(raw, cfg, true)
	if e != nil {
		return e
	}
	b, e := message(c, 16)
	if e != nil {
		return e
	}
	if !bytes.Contains(b, wide("dummy-token")) || authorize(b, "azure", "local-test") || le.Uint16(b[46:]) != 0 || le.Uint16(b[42:]) != 0 {
		return bad
	}
	ack := []byte{0xad, 12, 0, 1, 0x74, 0, 0, 4, 1, 'X', 0, 15, 0, 0, 0, 0xae, 2, 0, 0, 0, 0, 255}
	done := append([]byte{0xfd}, make([]byte, 12)...)
	if e = send(c, 4, append(ack, done...)); e != nil {
		return e
	}
	q, e := message(c, 1)
	if e != nil {
		return e
	}
	if !bytes.Contains(q, wide("SELECT 1")) {
		return bad
	}
	result := []byte{0x81, 1, 0, 0, 0, 0, 0, 0, 0, 0x38, 0, 0xd1, 1, 0, 0, 0}
	return send(c, 4, append(result, done...))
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
	upstream, e := localTLS(true, "127.0.0.1", "", "")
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
		old := dir
		t.Cleanup(func() { dir = old })
		dir = t.TempDir()
		cert("init")
		crt, key = dir+"/server.pem", dir+"/server.key"
		store := dir + "/test.jks"
		if out, e := exec.Command("keytool", "-importcert", "-noprompt", "-file", dir+"/ca.pem", "-keystore", store, "-storepass", "changeit").CombinedOutput(); e != nil {
			t.Fatalf("%s", out)
		}
		javaArgs = []string{"-Djavax.net.ssl.trustStore=" + store, "-Djavax.net.ssl.trustStorePassword=changeit"}
		trust = "false"
	}
	local, e := localTLS(mode != "plaintext", "127.0.0.1", crt, key)
	if e != nil {
		t.Fatal(e)
	}
	front, back := listener(t), listener(t)
	p := instance{dial: &net.Dialer{}, host: "localhost", target: back.Addr().String(), timeout: 10 * time.Second, local: local, roots: roots, username: "azure", password: "local-test", auth: &identity{cached: azcore.AccessToken{Token: "dummy-token", ExpiresOn: time.Now().Add(time.Hour)}}}
	if mode == "passwordless" {
		p.username, p.password, p.passwordless = "user@example.com", "", true
	}
	if mode == "long-username" {
		p.username = strings.Repeat("x", maxLocalUsernameUnits-len("@example.com")) + "@example.com"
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

	javaArgs = append(javaArgs, "-cp", jar, "tests/Local.java", port, trust, encrypt, p.username, p.password)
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
func TestLocalPassword(t *testing.T) {
	b := make([]byte, 94)
	le.PutUint16(b[40:], 94)
	le.PutUint16(b[42:], 5)
	b = append(b, wide("azure")...)
	le.PutUint16(b[44:], uint16(len(b)))
	le.PutUint16(b[46:], 1)
	b = append(b, 0x24, 0xa5)
	if !authorize(b, "azure", "\x18") || authorize(b, "azure", "wrong") {
		t.Fatal("password check")
	}
}
func TestMalformed(t *testing.T) {
	for _, b := range [][]byte{{0xae}, {0xe3, 255, 255}, {0xae, 2, 255, 255, 255, 255}, {0xfd}} {
		if _, _, e := response(b, true); e == nil {
			t.Fatal(b)
		}
	}
}

func TestLoginPreservesClientDatabase(t *testing.T) {
	for _, name := range []string{"", "client_choice", "Łódź_🌍"} {
		for _, token := range []string{"", "test-token"} {
			input := make([]byte, 94)
			input[7] = 0x74
			expected := wide(name)
			le.PutUint16(input[68:], uint16(len(input)))
			le.PutUint16(input[70:], uint16(len(expected)/2))
			input = append(input, expected...)
			le.PutUint32(input, uint32(len(input)))
			host := "example.database.windows.net"
			out, err := login(input, host, token, true)
			if err != nil {
				t.Fatal(err)
			}
			got, err := field(out, 68)
			if err != nil || !bytes.Equal(got, expected) {
				t.Fatalf("database %q changed, Entra=%t: %v", name, token != "", err)
			}
			server, err := field(out, 52)
			if err != nil || !bytes.Equal(server, wide(host)) {
				t.Fatal("logical server missing")
			}
		}
	}
}
