package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"syscall"

	"golang.org/x/net/proxy"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/azure/identity"
	"azure-sql-proxy/internal/localtls"
	server "azure-sql-proxy/internal/proxy"
)

func setup(ctx context.Context, s settings) *server.Instance {
	p := &server.Instance{Timeout: s.duration("connect-timeout"), Idle: s.duration("idle-timeout"), Limit: s.num("max-connections")}
	switch s.str("dns-mode") {
	case "arm":
	case "proxy":
		if s.str("socks5") == "" {
			check(fmt.Errorf("proxy DNS requires SOCKS5"))
		}
	case "auto", "local":
	default:
		check(fmt.Errorf("invalid dns-mode"))
	}
	if s.str("socks5-username") != "" && s.str("socks5-password-file") == "" {
		check(fmt.Errorf("SOCKS5 password file required"))
	}
	if p.Timeout == 0 {
		check(fmt.Errorf("positive connect-timeout required"))
	}
	p.Address = net.JoinHostPort(s.str("address"), strconv.Itoa(s.num("port")))
	check(validateLocalAuth(s))
	route, err := discovery.Resolve(ctx, discovery.Request{
		Server: s.str("server"), Subscription: s.str("subscription"), Endpoint: s.str("private-endpoint-id"),
		RemoteIP: s.str("remote-ip"), Private: s.yes("private-ip"), Mode: s.str("dns-mode"),
	})
	check(err)
	p.Host, p.Engine = route.Host, route.Engine
	target := route.Host
	if route.IP != "" {
		target = route.IP
		if s.str("remote-ip") == "" {
			slog.Info("Resolved database destination", "server", p.Host, "ip", route.IP)
		}
	}
	p.Target = net.JoinHostPort(target, strconv.Itoa(s.num("remote-port")))
	direct := &net.Dialer{}
	if p.Engine != discovery.SQL {
		direct.Control = func(_, addr string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return err
			}
			if net.ParseIP(host).IsLoopback() {
				return fmt.Errorf("Azure database resolves to loopback; specify --remote-ip or use SOCKS5 DNS")
			}
			return nil
		}
	}
	p.Dial = direct
	if sock := s.str("socks5"); sock != "" {
		var a *proxy.Auth
		if s.str("socks5-username") != "" {
			a = &proxy.Auth{User: s.str("socks5-username"), Password: secret(s.str("socks5-password-file"))}
		}
		d, e := proxy.SOCKS5("tcp", sock, a, &net.Dialer{})
		check(e)
		p.Dial = d.(proxy.ContextDialer)
		p.SocksAddress = sock
	}
	if p.Engine != discovery.SQL {
		if s.str("tls-cert") != "" || s.str("tls-key") != "" || s.str("local-password-file") != "" || s.str("local-auth") != "session" || s.str("local-username") != "" {
			check(fmt.Errorf("proxy TLS and local password options apply only to Azure SQL"))
		}
		return p
	}
	if s.yes("auto-entra-authn") {
		cred, e := identity.Credential(s.str("credential-source"), s.str("tenant-id"))
		check(e)
		p.Auth = identity.New(cred)
		p.Passwordless = s.str("local-auth") == "passwordless"
	}
	p.Local, err = localtls.Config(s.yes("local-tls"), s.str("address"), s.str("tls-cert"), s.str("tls-key"))
	check(err)
	return p
}
