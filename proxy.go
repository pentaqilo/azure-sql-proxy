package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"golang.org/x/net/proxy"
	"io"
	"log/slog"
	"net"
	"sync/atomic"
	"time"
)

type instance struct {
	logins                          loginLimiter
	engine                          databaseEngine
	host, target, address, password string
	username                        string
	passwordless                    bool
	timeout, idle                   time.Duration
	local                           *tls.Config
	roots                           *x509.CertPool
	dial                            proxy.ContextDialer
	socksAddress                    string
	auth                            *identity
	limit                           int
}

var active, total, failed, sent, received atomic.Int64
var durationNS, latencyNS, refreshes, refreshErrors, socksErrors, tlsErrors atomic.Int64

func (p *instance) dialUpstream(ctx context.Context) (net.Conn, error) {
	var c net.Conn
	var e error
	if p.socksAddress != "" && p.engine != azureSQL {
		// Keep the underlying TCP socket so the relay can propagate half-closes.
		tunnel, ok := p.dial.(interface {
			DialWithConn(context.Context, net.Conn, string, string) (net.Addr, error)
		})
		if !ok {
			return nil, errors.New("SOCKS5 dialer cannot reuse a TCP connection")
		}
		var direct net.Dialer
		c, e = direct.DialContext(ctx, "tcp", p.socksAddress)
		if e == nil {
			if _, e = tunnel.DialWithConn(ctx, c, "tcp", p.target); e != nil {
				c.Close()
			}
		}
	} else {
		c, e = p.dial.DialContext(ctx, "tcp", p.target)
	}
	if e != nil {
		if _, direct := p.dial.(*net.Dialer); !direct {
			socksErrors.Add(1)
		}
		return nil, e
	}
	return c, nil
}
func (p *instance) upstream(ctx context.Context) (*tls.Conn, bool, error) {
	c, e := p.dialUpstream(ctx)
	if e != nil {
		return nil, false, e
	}
	ok := false
	defer func() {
		if !ok {
			c.Close()
		}
	}()
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	if e = send(c, 18, prelogin(1, p.auth != nil)); e != nil {
		return nil, false, e
	}
	b, e := message(c, 4)
	if e != nil {
		return nil, false, fmt.Errorf("upstream prelogin: %w", e)
	}
	if v := option(b, 1); v != 1 && v != 3 {
		return nil, false, errors.New("upstream encryption unavailable")
	}
	t, e := handshake(c, &tls.Config{ServerName: p.host, RootCAs: p.roots, DynamicRecordSizingDisabled: true, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}, false)
	if e != nil {
		tlsErrors.Add(1)
		return nil, false, fmt.Errorf("upstream TLS: %w", e)
	}
	ok = true
	return t, option(b, 6) == 1, nil
}
func (p *instance) serve(c net.Conn) error {
	defer c.Close()
	start := time.Now()
	defer func() { durationNS.Add(time.Since(start).Nanoseconds()) }()
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	if p.engine == azureMySQL || p.engine == azurePostgres {
		remote, err := p.dialUpstream(ctx)
		if err != nil {
			return err
		}
		defer remote.Close()
		latencyNS.Add(time.Since(start).Nanoseconds())
		return p.relay(c, remote, true)
	}
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	b, e := message(c, 18)
	if e != nil {
		return e
	}
	client := c
	enc := option(b, 1)
	if p.local == nil {
		peer, ok := c.RemoteAddr().(*net.TCPAddr)
		if !ok || !peer.IP.IsLoopback() {
			return errors.New("plaintext requires a loopback client")
		}
		// ENCRYPT_NOT_SUP avoids even the login-only TLS exchange of ENCRYPT_OFF.
		if enc != 0 && enc != 2 {
			return errors.New("local TLS disabled; client must explicitly allow unencrypted TDS")
		}
		if e = send(c, 4, prelogin(2, false)); e != nil {
			return e
		}
	} else {
		if enc > 1 {
			return errors.New("client must support encryption")
		}
		if e = send(c, 4, prelogin(3, false)); e != nil {
			return e
		}
		client, e = handshake(c, p.local, true)
		if e != nil {
			tlsErrors.Add(1)
			return fmt.Errorf("local TLS: %w", e)
		}
	}
	b, e = message(client, 16)
	if e != nil {
		return fmt.Errorf("local LOGIN7: %w", e)
	}
	var token string
	if p.auth != nil {
		if !p.checkLogin(b, c.RemoteAddr(), time.Now()) {
			msg := wide("Local proxy authentication failed")
			body := le.AppendUint32(nil, 18456)
			body = append(body, 1, 14)
			body = le.AppendUint16(body, uint16(len(msg)/2))
			body = append(body, msg...)
			body = append(body, 0, 0, 1, 0, 0, 0)
			errPacket := append(le.AppendUint16([]byte{0xaa}, uint16(len(body))), body...)
			send(client, 4, append(errPacket, 0xfd, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0))
			return errors.New("local authentication failed")
		}
		token, e = p.auth.token(ctx)
		if e != nil {
			return e
		}
	}
	remote, echo, e := p.upstream(ctx)
	if e != nil {
		return e
	}
	defer remote.Close()
	request, e := login(b, p.host, token, echo)
	if e != nil {
		return e
	}
	slog.Debug("FEDAUTH negotiation", "echo", echo, "packetSize", le.Uint32(b[8:]), "fragmented", len(request) > 4088)
	if e = send(remote, 16, request); e != nil {
		return e
	}
	reply, e := message(remote, 4)
	if e != nil {
		return fmt.Errorf("upstream login: %w", e)
	}
	reply, ack, e := response(reply, p.auth != nil)
	if e != nil {
		return e
	}
	if e = send(client, 4, reply); e != nil {
		return e
	}
	if !ack {
		return errors.New("SQL login rejected")
	}
	latencyNS.Add(time.Since(start).Nanoseconds())
	slog.Debug("LOGINACK", "server", p.host)
	client.SetDeadline(time.Time{})
	remote.SetDeadline(time.Time{})
	return p.relay(client, remote, false)
}

func (p *instance) relay(client, remote net.Conn, halfClose bool) error {
	done := make(chan error, 2)
	pump := func(dst, src net.Conn, count *atomic.Int64) {
		buf := make([]byte, 32768)
		for {
			if p.idle > 0 {
				deadline := time.Now().Add(p.idle)
				src.SetDeadline(deadline)
				dst.SetDeadline(deadline)
			}
			n, err := src.Read(buf)
			if n > 0 {
				written, writeErr := dst.Write(buf[:n])
				count.Add(int64(written))
				if writeErr != nil {
					done <- writeErr
					return
				}
			}
			if err != nil {
				if halfClose && errors.Is(err, io.EOF) {
					if writer, ok := dst.(interface{ CloseWrite() error }); ok {
						done <- writer.CloseWrite()
						return
					}
				}
				done <- err
				return
			}
		}
	}
	go pump(client, remote, &received)
	go pump(remote, client, &sent)
	err := <-done
	if !halfClose || err != nil {
		for _, conn := range []net.Conn{client, remote} {
			if tlsConn, ok := conn.(*tls.Conn); ok {
				conn = tlsConn.NetConn()
			}
			conn.Close()
		}
	}
	other := <-done
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return other
	}
	return err
}

// Strip the FEDAUTH acknowledgement that a SQL-password client did not request.
func response(b []byte, fed bool) ([]byte, bool, error) {
	var out []byte
	ack := false
	for len(b) > 0 {
		n := 0
		switch b[0] {
		case 0xfd, 0xfe, 0xff:
			n = 13
		case 0xe3, 0xaa, 0xab, 0xad, 0xed, 0xa9:
			if len(b) < 3 {
				return nil, false, bad
			}
			n = 3 + int(le.Uint16(b[1:]))
			if b[0] == 0xe3 && n > 3 && len(b) >= 4 && b[3] == 20 {
				return nil, false, errors.New("Azure SQL Redirect unsupported; Proxy policy required")
			}
			if b[0] == 0xad {
				ack = true
			}
		case 0xae:
			b = b[1:]
			var features []byte
			for len(b) > 0 && b[0] != 255 {
				if len(b) < 5 {
					return nil, false, bad
				}
				size := uint64(le.Uint32(b[1:])) + 5
				if size > uint64(len(b)) {
					return nil, false, bad
				}
				if !fed || b[0] != 2 {
					features = append(features, b[:size]...)
				}
				b = b[size:]
			}
			if len(b) == 0 {
				return nil, false, bad
			}
			b = b[1:]
			if len(features) > 0 {
				out = append(out, 0xae)
				out = append(out, features...)
				out = append(out, 255)
			}
			continue
		default:
			return nil, false, fmt.Errorf("unexpected login token %x", b[0])
		}
		if n > len(b) {
			return nil, false, bad
		}
		out = append(out, b[:n]...)
		b = b[n:]
	}
	return out, ack, nil
}

// probe performs an actual FEDAUTH login without running SQL or printing server messages.
func (p *instance) probe(c net.Conn, token string, echo bool) error {
	b := make([]byte, 94)
	le.PutUint32(b, 94)
	le.PutUint32(b[4:], 0x74000004)
	le.PutUint32(b[8:], 4096)
	b[24], b[25] = 0xe0, 3
	req, e := login(b, p.host, token, echo)
	if e != nil {
		return e
	}
	if e = send(c, 16, req); e != nil {
		return e
	}
	r, e := message(c, 4)
	if e != nil {
		return e
	}
	_, ok, e := response(r, true)
	if e != nil {
		return e
	}
	if !ok {
		if len(r) >= 7 && r[0] == 0xaa {
			return fmt.Errorf("SQL login rejected (SQL error %d), verify Entra principal and database access", le.Uint32(r[3:]))
		}
		return errors.New("no SQL LOGINACK")
	}
	return nil
}

func (p *instance) authorizeLocal(b []byte, remote net.Addr) bool {
	if p.passwordless {
		peer, ok := remote.(*net.TCPAddr)
		if !ok || !peer.IP.IsLoopback() || p.password != "" {
			return false
		}
	} else if p.password == "" {
		return false
	}
	return authorize(b, p.username, p.password)
}
