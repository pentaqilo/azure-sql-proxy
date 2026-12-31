package transport

import (
	"context"
	"errors"
	"net"

	"golang.org/x/net/proxy"

	"azure-sql-proxy/internal/metrics"
)

func Dial(ctx context.Context, dial proxy.ContextDialer, target, socksAddress string, native bool) (net.Conn, error) {
	var c net.Conn
	var e error
	if socksAddress != "" && native {
		// Keep the underlying TCP socket so the relay can propagate half-closes.
		tunnel, ok := dial.(interface {
			DialWithConn(context.Context, net.Conn, string, string) (net.Addr, error)
		})
		if !ok {
			return nil, errors.New("SOCKS5 dialer cannot reuse a TCP connection")
		}
		var direct net.Dialer
		c, e = direct.DialContext(ctx, "tcp", socksAddress)
		if e == nil {
			if _, e = tunnel.DialWithConn(ctx, c, "tcp", target); e != nil {
				c.Close()
			}
		}
	} else {
		c, e = dial.DialContext(ctx, "tcp", target)
	}
	if e != nil {
		if _, direct := dial.(*net.Dialer); !direct {
			metrics.SocksErrors.Add(1)
		}
		return nil, e
	}
	return c, nil
}
