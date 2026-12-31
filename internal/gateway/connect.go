// Package gateway accepts CONNECT requests for a single configured HTTPS origin.
package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"azure-sql-proxy/internal/transport"
)

const maxHeaderBytes = 16 << 10

// Serve never uses client input to choose a dial target. The SDK owns TLS.
func Serve(ctx context.Context, client net.Conn, host string, dial func(context.Context) (net.Conn, error), idle time.Duration) error {
	peer, ok := client.RemoteAddr().(*net.TCPAddr)
	if !ok || !peer.IP.IsLoopback() {
		return errors.New("gateway requires a loopback client")
	}
	deadline, _ := ctx.Deadline()
	if err := client.SetDeadline(deadline); err != nil {
		return err
	}
	input := bufio.NewReader(io.LimitReader(client, maxHeaderBytes))
	req, err := http.ReadRequest(input)
	if err != nil {
		return reject(client, http.StatusBadRequest)
	}
	if req.Method != http.MethodConnect {
		return reject(client, http.StatusMethodNotAllowed)
	}
	if req.ProtoMajor != 1 || req.ContentLength != 0 || len(req.TransferEncoding) > 0 {
		return reject(client, http.StatusBadRequest)
	}
	if !strings.EqualFold(req.RequestURI, net.JoinHostPort(host, "443")) {
		return reject(client, http.StatusForbidden)
	}
	upstream, err := dial(ctx)
	if err != nil {
		return reject(client, http.StatusBadGateway)
	}
	defer upstream.Close()
	if err := upstream.SetDeadline(deadline); err != nil {
		return err
	}
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return err
	}
	// ReadRequest may have buffered the beginning of the TLS handshake.
	if _, err := io.CopyN(upstream, input, int64(input.Buffered())); err != nil {
		return err
	}
	if err := client.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := upstream.SetDeadline(time.Time{}); err != nil {
		return err
	}
	return transport.Relay(idle, client, upstream, false)
}

// Never include request headers or parser errors in diagnostics.
func reject(c net.Conn, status int) error {
	reason := http.StatusText(status)
	fmt.Fprintf(c, "HTTP/1.1 %d %s\r\nConnection: close\r\nContent-Length: 0\r\n\r\n", status, reason)
	return fmt.Errorf("gateway CONNECT: %s", reason)
}
