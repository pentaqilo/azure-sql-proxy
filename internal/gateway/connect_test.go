package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type localConn struct{ net.Conn }

func (localConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }

const host = "sample.documents.azure.com"
const connect = "CONNECT " + host + ":443 HTTP/1.1\r\nHost: " + host + ":443\r\n"

func TestPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, request string
		code          int
	}{
		{"other account", "CONNECT other.documents.azure.com:443 HTTP/1.1\r\n", 403},
		{"different port", "CONNECT " + host + ":444 HTTP/1.1\r\n", 403},
		{"plain http", "GET / HTTP/1.1\r\n", 405},
		{"body", connect + "Content-Length: 1\r\n", 400},
		{"large", connect + "X: " + strings.Repeat("x", maxHeaderBytes) + "\r\n", 400},
		{"malformed", "secret\r\n", 400},
		{"unreachable", connect, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s := net.Pipe()
			defer c.Close()
			c.SetDeadline(time.Now().Add(2 * time.Second))
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			go func() { io.WriteString(c, tc.request+"Proxy-Authorization: secret\r\n\r\n") }()
			result := make(chan error, 1)
			dialed := false
			go func() {
				defer s.Close()
				result <- Serve(ctx, localConn{s}, host, func(context.Context) (net.Conn, error) { dialed = true; return nil, errors.New("secret") }, 0)
			}()
			response, _ := io.ReadAll(c)
			err := <-result
			if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(string(response), "secret") || !strings.HasPrefix(string(response), fmt.Sprintf("HTTP/1.1 %d ", tc.code)) || dialed != (tc.code == 502) {
				t.Fatalf("status %q, err %v, dialed %v", response, err, dialed)
			}
		})
	}
}

func TestBufferedPayload(t *testing.T) {
	c, s := net.Pipe()
	remote, backend := net.Pipe()
	defer c.Close()
	defer backend.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	backend.SetDeadline(deadline)
	done := make(chan error, 1)
	go func() {
		defer s.Close()
		done <- Serve(ctx, localConn{s}, host, func(context.Context) (net.Conn, error) { return remote, nil }, time.Second)
	}()
	payload := "early TLS data"
	go io.WriteString(c, connect+"\r\n"+payload)
	r := bufio.NewReader(c)
	status, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 200 ") {
		t.Fatal(status, err)
	}
	if _, err = r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, len(payload))
	if _, err = io.ReadFull(backend, b); err != nil || string(b) != payload {
		t.Fatal(string(b), err)
	}
	c.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("relay did not stop")
	}
}
