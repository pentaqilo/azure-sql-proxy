package cli

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"azure-sql-proxy/internal/azure/discovery"
	"azure-sql-proxy/internal/proxy"
	"azure-sql-proxy/internal/status"
)

func Run(version string) {
	if len(os.Args) > 1 && os.Args[1] == "cert" {
		state()
		if len(os.Args) != 3 {
			check(fmt.Errorf("cert init|rotate|status|export"))
		}
		switch os.Args[2] {
		case "init", "rotate", "status", "export":
			cert(os.Args[2])
		default:
			check(fmt.Errorf("unknown cert action"))
		}
		return
	}
	doctor := len(os.Args) > 1 && os.Args[1] == "doctor"
	if doctor {
		os.Args = os.Args[1:]
	}
	rows := configs(version)
	addresses := make(map[string]bool, len(rows))
	for _, s := range rows {
		address := net.JoinHostPort(s.str("address"), strconv.Itoa(s.num("port")))
		if addresses[address] {
			check(fmt.Errorf("duplicate listener %s; assign an explicit port with ?port=", address))
		}
		addresses[address] = true
	}
	g := rows[0]
	opt := &slog.HandlerOptions{}
	if g.yes("debug-logs") {
		opt.Level = slog.LevelDebug
	}
	if g.yes("quiet") {
		opt.Level = slog.LevelError
	}
	var h slog.Handler = slog.NewTextHandler(os.Stderr, opt)
	if g.yes("structured-logs") {
		h = slog.NewJSONHandler(os.Stderr, opt)
	}
	slog.SetDefault(slog.New(h))
	rest := g.yes("status-api")
	if rest && !net.ParseIP(g.str("http-address")).IsLoopback() {
		check(fmt.Errorf("--status-api requires a numeric loopback --http-address"))
	}
	var endpoints []status.Listener
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workers, listeners sync.WaitGroup
	instances := make([]*proxy.Instance, 0, len(rows))
	lookup := startupLookup(azureCLIUserName)
	for _, s := range rows {
		p := setup(ctx, s)
		if p.Auth != nil {
			authCtx, cancel := context.WithTimeout(ctx, p.Timeout)
			_, err := p.Auth.Token(authCtx)
			cancel()
			check(err)
			slog.Info("Upstream Entra credentials verified independently of the local username", "server", p.Host, "credential_source", s.str("credential-source"))
			slog.Debug("Check the effective identity in the connected database with SELECT SUSER_SNAME(), USER_NAME()")
		}
		if doctor || s.yes("run-connection-test") {
			test, cancel := context.WithTimeout(ctx, p.Timeout)
			check(p.TestConnection(test))
			cancel()
			if doctor {
				l, e := net.Listen("tcp", p.Address)
				check(e)
				l.Close()
				slog.Info("local port available", "address", p.Address)
				continue
			}
		}
		if p.Auth != nil {
			usernameCtx, cancel := context.WithTimeout(ctx, p.Timeout)
			var err error
			p.Username, err = resolveLocalUsername(usernameCtx, s, lookup)
			cancel()
			check(err)
			p.Password, err = localPassword(s)
			check(err)
		}
		instances = append(instances, p)
	}
	// Finish all credential checks before accepting any clients.
	for _, p := range instances {
		l, e := net.Listen("tcp", p.Address)
		check(e)
		if p.Engine == discovery.SQL && p.Local == nil {
			slog.Warn("Local TLS disabled. Credentials and queries are exposed on loopback. Azure TLS remains enabled.")
		}
		slog.Info("listening", "address", l.Addr(), "server", p.Host, "engine", p.Engine.Name)
		if p.Engine.Protocol == discovery.Gateway {
			slog.Info("Cosmos DB for NoSQL", "mode", "gateway", "authentication", "client", "proxy", "http://"+l.Addr().String(), "endpoint", "https://"+p.Host)
		}
		if p.Passwordless {
			slog.Warn("Passwordless Entra listener. Local processes can use the proxy identity.", "address", l.Addr())
		}
		if p.Auth != nil {
			slog.Info("Local client login", "address", l.Addr(), "username", p.Username, "passwordless", p.Passwordless)
		}
		endpoints = append(endpoints, status.Listener{Engine: p.Engine.Name, Address: l.Addr().String()})
		p.Start(ctx, l, &listeners, &workers)
	}
	if doctor {
		return
	}
	if rest || g.yes("health-check") || g.yes("prometheus") {
		mux := status.Routes(version, endpoints, rest, g.yes("health-check"), g.yes("prometheus"))
		srv := http.Server{Addr: net.JoinHostPort(g.str("http-address"), g.str("http-port")), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() { check(srv.ListenAndServe()) }()
	}
	listeners.Wait()
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(g.duration("max-sigterm-delay")):
	}
}

func check(e error) {
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
