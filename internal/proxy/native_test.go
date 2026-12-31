package proxy

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/localtls"
	"azure-sql-proxy/internal/tds"
	"azure-sql-proxy/internal/transport"
)

func TestNativeRelay(t *testing.T) {
	for _, engine := range []discovery.Engine{discovery.MySQL, discovery.Postgres} {
		t.Run(engine.Name, func(t *testing.T) {
			server, front := listener(t), listener(t)
			dialer := proxy.ContextDialer(&net.Dialer{})
			var socksAddr string
			if engine == discovery.MySQL {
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
					transport.Relay(0, c, upstream, true)
				}()
				d, err := proxy.SOCKS5("tcp", socksAddr, nil, &net.Dialer{})
				if err != nil {
					t.Fatal(err)
				}
				dialer = d.(proxy.ContextDialer)
			}
			p := Instance{Engine: engine, Target: server.Addr().String(), Dial: dialer, SocksAddress: socksAddr, Timeout: time.Second, Idle: 3 * time.Second}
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
				if engine == discovery.MySQL {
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
			if engine == discovery.MySQL {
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

func TestNativeTLSIdentity(t *testing.T) {
	for _, name := range []string{"localhost", "wrong.example"} {
		t.Run(name, func(t *testing.T) {
			server, front := listener(t), listener(t)
			certificate, err := localtls.TemporaryCertificate()
			if err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(certificate.Leaf)
			p := Instance{Engine: discovery.Postgres, Target: server.Addr().String(), Dial: &net.Dialer{}, Timeout: time.Second, Idle: 3 * time.Second}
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
					upstream <- tds.ErrMalformed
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
