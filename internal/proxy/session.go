package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"time"

	"golang.org/x/net/proxy"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/gateway"
	"azure-sql-proxy/internal/metrics"
	"azure-sql-proxy/internal/tds"
	"azure-sql-proxy/internal/transport"
)

type Instance struct {
	logins                          loginLimiter
	Engine                          discovery.Engine
	Host, Target, Address, Password string
	Username                        string
	Passwordless                    bool
	Timeout, Idle                   time.Duration
	Local                           *tls.Config
	Roots                           *x509.CertPool
	Dial                            proxy.ContextDialer
	SocksAddress                    string
	Auth                            TokenProvider
	Limit                           int
}

type TokenProvider interface {
	Token(context.Context) (string, error)
}

func (p *Instance) dialUpstream(ctx context.Context) (net.Conn, error) {
	return transport.Dial(ctx, p.Dial, p.Target, p.SocksAddress, p.Engine.Protocol == discovery.Stream)
}

func (p *Instance) upstream(ctx context.Context) (*tls.Conn, bool, error) {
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
	if e = tds.Send(c, 18, tds.Prelogin(1, p.Auth != nil)); e != nil {
		return nil, false, e
	}
	b, e := tds.Message(c, 4)
	if e != nil {
		return nil, false, fmt.Errorf("upstream prelogin: %w", e)
	}
	if v := tds.Option(b, 1); v != 1 && v != 3 {
		return nil, false, errors.New("upstream encryption unavailable")
	}
	t, e := tds.Handshake(c, &tls.Config{ServerName: p.Host, RootCAs: p.Roots, DynamicRecordSizingDisabled: true, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}, false)
	if e != nil {
		metrics.TlsErrors.Add(1)
		return nil, false, fmt.Errorf("upstream TLS: %w", e)
	}
	ok = true
	return t, tds.Option(b, 6) == 1, nil
}

func (p *Instance) serve(c net.Conn) error {
	defer c.Close()
	start := time.Now()
	defer func() { metrics.DurationNS.Add(time.Since(start).Nanoseconds()) }()
	ctx, cancel := context.WithTimeout(context.Background(), p.Timeout)
	defer cancel()
	switch p.Engine.Protocol {
	case discovery.Gateway:
		return gateway.Serve(ctx, c, p.Host, func(ctx context.Context) (net.Conn, error) {
			remote, err := p.dialUpstream(ctx)
			if err == nil {
				metrics.LatencyNS.Add(time.Since(start).Nanoseconds())
			}
			return remote, err
		}, p.Idle)
	case discovery.Stream:
		remote, err := p.dialUpstream(ctx)
		if err != nil {
			return err
		}
		defer remote.Close()
		metrics.LatencyNS.Add(time.Since(start).Nanoseconds())
		return transport.Relay(p.Idle, c, remote, true)
	}
	deadline, _ := ctx.Deadline()
	c.SetDeadline(deadline)
	b, e := tds.Message(c, 18)
	if e != nil {
		return e
	}
	client := c
	enc := tds.Option(b, 1)
	if p.Local == nil {
		peer, ok := c.RemoteAddr().(*net.TCPAddr)
		if !ok || !peer.IP.IsLoopback() {
			return errors.New("plaintext requires a loopback client")
		}
		// ENCRYPT_NOT_SUP avoids even the login-only TLS exchange of ENCRYPT_OFF.
		if enc != 0 && enc != 2 {
			return errors.New("local TLS disabled; client must explicitly allow unencrypted TDS")
		}
		if e = tds.Send(c, 4, tds.Prelogin(2, false)); e != nil {
			return e
		}
	} else {
		if enc > 1 {
			return errors.New("client must support encryption")
		}
		if e = tds.Send(c, 4, tds.Prelogin(3, false)); e != nil {
			return e
		}
		client, e = tds.Handshake(c, p.Local, true)
		if e != nil {
			metrics.TlsErrors.Add(1)
			return fmt.Errorf("local TLS: %w", e)
		}
	}
	b, e = tds.Message(client, 16)
	if e != nil {
		return fmt.Errorf("local LOGIN7: %w", e)
	}
	var token string
	if p.Auth != nil {
		if !p.checkLogin(b, c.RemoteAddr(), time.Now()) {
			msg := tds.Wide("Local proxy authentication failed")
			body := binary.LittleEndian.AppendUint32(nil, 18456)
			body = append(body, 1, 14)
			body = binary.LittleEndian.AppendUint16(body, uint16(len(msg)/2))
			body = append(body, msg...)
			body = append(body, 0, 0, 1, 0, 0, 0)
			errPacket := append(binary.LittleEndian.AppendUint16([]byte{0xaa}, uint16(len(body))), body...)
			tds.Send(client, 4, append(errPacket, 0xfd, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0))
			return errors.New("local authentication failed")
		}
		token, e = p.Auth.Token(ctx)
		if e != nil {
			return e
		}
	}
	remote, echo, e := p.upstream(ctx)
	if e != nil {
		return e
	}
	defer remote.Close()
	request, e := tds.Login(b, p.Host, token, echo)
	if e != nil {
		return e
	}
	slog.Debug("FEDAUTH negotiation", "echo", echo, "packetSize", binary.LittleEndian.Uint32(b[8:]), "fragmented", len(request) > 4088)
	if e = tds.Send(remote, 16, request); e != nil {
		return e
	}
	reply, e := tds.Message(remote, 4)
	if e != nil {
		return fmt.Errorf("upstream login: %w", e)
	}
	reply, ack, e := tds.Response(reply, p.Auth != nil)
	if e != nil {
		return e
	}
	if e = tds.Send(client, 4, reply); e != nil {
		return e
	}
	if !ack {
		return errors.New("SQL login rejected")
	}
	metrics.LatencyNS.Add(time.Since(start).Nanoseconds())
	slog.Debug("LOGINACK", "server", p.Host)
	client.SetDeadline(time.Time{})
	remote.SetDeadline(time.Time{})
	return transport.Relay(p.Idle, client, remote, false)
}

// probe performs an actual FEDAUTH login without running SQL or printing server messages.
func (p *Instance) probe(c net.Conn, token string, echo bool) error {
	b := make([]byte, 94)
	binary.LittleEndian.PutUint32(b, 94)
	binary.LittleEndian.PutUint32(b[4:], 0x74000004)
	binary.LittleEndian.PutUint32(b[8:], 4096)
	b[24], b[25] = 0xe0, 3
	req, e := tds.Login(b, p.Host, token, echo)
	if e != nil {
		return e
	}
	if e = tds.Send(c, 16, req); e != nil {
		return e
	}
	r, e := tds.Message(c, 4)
	if e != nil {
		return e
	}
	_, ok, e := tds.Response(r, true)
	if e != nil {
		return e
	}
	if !ok {
		if len(r) >= 7 && r[0] == 0xaa {
			return fmt.Errorf("SQL login rejected (SQL error %d), verify Entra principal and database access", binary.LittleEndian.Uint32(r[3:]))
		}
		return errors.New("no SQL LOGINACK")
	}
	return nil
}

func (p *Instance) authorizeLocal(b []byte, remote net.Addr) bool {
	if p.Passwordless {
		peer, ok := remote.(*net.TCPAddr)
		if !ok || !peer.IP.IsLoopback() || p.Password != "" {
			return false
		}
	} else if p.Password == "" {
		return false
	}
	return tds.Authorize(b, p.Username, p.Password)
}
