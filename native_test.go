package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/pflag"
	"golang.org/x/net/proxy"
)

func TestEngineRouting(t *testing.T) {
	for _, engine := range []databaseEngine{azureSQL, azureMySQL, azurePostgres} {
		host := "sample." + engine.suffix
		fs := pflag.NewFlagSet("native", pflag.ContinueOnError)
		defaults := registerOptions(fs)
		if err := fs.Parse([]string{host}); err != nil {
			t.Fatal(err)
		}
		s := mergedConfigs(fs, defaults)[0]
		if s.num("port") != engine.port || s.num("remote-port") != engine.port {
			t.Fatalf("%s ports: %v", host, s)
		}
		ip, err := lookupRecord(host, func(args ...string) (string, error) {
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, engine.privateZone) {
				t.Fatalf("incorrect zone: %s", joined)
			}
			if strings.Contains(joined, "record-set") {
				if !strings.Contains(joined, "--name sample ") {
					t.Fatalf("incorrect record: %s", joined)
				}
				return "10.1.2.3", nil
			}
			return "dns-group", nil
		})
		if err != nil || ip != "10.1.2.3" {
			t.Fatal(ip, err)
		}
	}
}

func TestNativeRelay(t *testing.T) {
	for _, engine := range []databaseEngine{azureMySQL, azurePostgres} {
		t.Run(engine.name, func(t *testing.T) {
			server, front := listener(t), listener(t)
			dialer := proxy.ContextDialer(&net.Dialer{})
			var socksAddr string
			if engine == azureMySQL {
				socks := listener(t)
				socksAddr = socks.Addr().String()
				go func() {
					c, err := socks.Accept()
					if err != nil {
						return
					}
					defer c.Close()
					c.SetDeadline(time.Now().Add(4 * time.Second))
					b := make([]byte, 3)
					if _, err = io.ReadFull(c, b); err != nil || !bytes.Equal(b, []byte{5, 1, 0}) {
						return
					}
					if _, err = c.Write([]byte{5, 0}); err != nil {
						return
					}
					request := make([]byte, 10)
					if _, err = io.ReadFull(c, request); err != nil || request[3] != 1 {
						return
					}
					upstream, err := net.Dial("tcp", server.Addr().String())
					if err != nil {
						return
					}
					defer upstream.Close()
					if _, err = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
						return
					}
					(&instance{}).relay(c, upstream, true)
				}()
				d, err := proxy.SOCKS5("tcp", socksAddr, nil, &net.Dialer{})
				if err != nil {
					t.Fatal(err)
				}
				dialer = d.(proxy.ContextDialer)
			}
			p := instance{engine: engine, target: server.Addr().String(), dial: dialer, socksAddress: socksAddr, timeout: time.Second, idle: 3 * time.Second}
			done := make(chan error, 1)
			go func() {
				c, e := front.Accept()
				if e == nil {
					e = p.serve(c)
				}
				done <- e
			}()
			go func() {
				c, err := server.Accept()
				if err != nil {
					return
				}
				defer c.Close()
				if engine == azureMySQL {
					io.WriteString(c, "greeting\n")
				}
				data, err := io.ReadAll(c)
				if err == nil {
					c.Write(data)
				}
			}()
			c, err := net.DialTCP("tcp", nil, front.Addr().(*net.TCPAddr))
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			r := bufio.NewReader(c)
			if engine == azureMySQL {
				if got, err := r.ReadString('\n'); err != nil || got != "greeting\n" {
					t.Fatal(got, err)
				}
			}
			payload := bytes.Repeat([]byte{0, 255, 42}, 50000)
			if _, err := c.Write(payload); err != nil {
				t.Fatal(err)
			}
			if err := c.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(r); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("received %d of %d: %v", len(got), len(payload), err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStatusAPI(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", statusHandler([]listenerStatus{{"mysql", "127.0.0.1:3306"}}))
	for _, tc := range []struct {
		method, host string
		code         int
	}{{"GET", "localhost:9090", 200}, {"GET", "[::1]:9090", 200}, {"GET", "example.org", 403}, {"POST", "localhost", 405}} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host+"/v1/status", nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(tc, w.Code)
		}
		if tc.code == 200 && !strings.Contains(w.Body.String(), `"engine":"mysql"`) {
			t.Fatal(w.Body.String())
		}
	}
}

func TestNativeTLSIdentity(t *testing.T) {
	for _, name := range []string{"localhost", "wrong.example"} {
		t.Run(name, func(t *testing.T) {
			server, front := listener(t), listener(t)
			certificate, err := temporaryCertificate()
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(certificate.Leaf)
			p := instance{engine: azurePostgres, target: server.Addr().String(), dial: &net.Dialer{}, timeout: time.Second, idle: 3 * time.Second}
			go func() {
				c, e := front.Accept()
				if e == nil {
					p.serve(c)
				}
			}()
			request := []byte{0, 0, 0, 8, 4, 210, 22, 47}
			upstream := make(chan error, 1)
			go func() {
				c, e := server.Accept()
				if e != nil {
					upstream <- e
					return
				}
				defer c.Close()
				c.SetDeadline(time.Now().Add(4 * time.Second))
				b := make([]byte, len(request))
				if _, e = io.ReadFull(c, b); e != nil {
					upstream <- e
					return
				}
				if !bytes.Equal(b, request) {
					upstream <- bad
					return
				}
				if _, e = c.Write([]byte("S")); e != nil {
					upstream <- e
					return
				}
				upstream <- tls.Server(c, &tls.Config{Certificates: []tls.Certificate{certificate}}).Handshake()
			}()
			c, err := net.Dial("tcp", front.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(4 * time.Second))
			if _, err = c.Write(request); err != nil {
				t.Fatal(err)
			}
			response := make([]byte, 1)
			if _, err = io.ReadFull(c, response); err != nil || response[0] != 'S' {
				t.Fatal(response, err)
			}
			err = tls.Client(c, &tls.Config{ServerName: name, RootCAs: roots}).Handshake()
			if name == "localhost" {
				if err != nil {
					t.Fatal(err)
				}
				if err := <-upstream; err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "certificate is valid for") {
				t.Fatal("wrong hostname accepted or unexpected error", err)
			}
		})
	}
}
