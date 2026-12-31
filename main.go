package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/pelletier/go-toml/v2"
	flag "github.com/spf13/pflag"
	"go.yaml.in/yaml/v3"
	"golang.org/x/net/proxy"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type settings map[string]any

func (s settings) str(k string) string {
	if v, ok := s[k]; ok {
		return fmt.Sprint(v)
	}
	return ""
}
func (s settings) num(k string) int {
	v, e := strconv.Atoi(s.str(k))
	check(e)
	if v < 1 || v > 65535 {
		check(fmt.Errorf("invalid %s", k))
	}
	return v
}
func (s settings) yes(k string) bool {
	v, e := parseSwitch(s.str(k))
	if e != nil {
		check(fmt.Errorf("--%s: %w", k, e))
	}
	return v
}
func (s settings) duration(k string) time.Duration {
	v, e := time.ParseDuration(s.str(k))
	check(e)
	if v < 0 {
		check(bad)
	}
	return v
}
func configs() []settings {
	fs := flag.NewFlagSet("azure-sql-proxy", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: azure-sql-proxy [doctor] [server ...] [flags]\n       azure-sql-proxy cert init|status|export|rotate\nBoolean flags accept on/off or true/false. A bare flag means on.")
		fs.PrintDefaults()
	}
	g := registerOptions(fs)
	check(fs.Parse(switchArgs(fs, os.Args[1:])))
	if fs.Lookup("version").Value.String() == "true" {
		fmt.Println(version)
		os.Exit(0)
	}
	return mergedConfigs(fs, g)
}
func mergedConfigs(fs *flag.FlagSet, g settings) []settings {
	delete(g, "port")
	delete(g, "remote-port")
	file := fs.Lookup("config-file").Value.String()
	if file == "" {
		file = os.Getenv("AZSQL_PROXY_CONFIG_FILE")
	}
	if file != "" {
		b, e := os.ReadFile(file)
		check(e)
		switch {
		case strings.HasSuffix(file, ".toml"):
			check(toml.Unmarshal(b, &g))
		case strings.HasSuffix(file, ".json"):
			check(json.Unmarshal(b, &g))
		default:
			check(yaml.Unmarshal(b, &g))
		}
	}
	var rows []settings
	if raw, ok := g["instances"]; ok {
		b, e := json.Marshal(raw)
		check(e)
		check(json.Unmarshal(b, &rows))
		delete(g, "instances")
	}
	if fs.NArg() > 0 {
		rows = nil
		delete(g, "instance-connection-name")
		for _, arg := range fs.Args() {
			name, q, _ := strings.Cut(arg, "?")
			m, e := url.ParseQuery(q)
			check(e)
			r := settings{"server": name}
			if m.Has("port") {
				r["port"] = m.Get("port")
			}
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		rows = []settings{{}}
	}
	defaultPorts := make(map[int]int)
	for i, r := range rows {
		s := settings{}
		for k, v := range g {
			s[k] = v
		}
		for k, v := range r {
			s[k] = v
		}
		fs.VisitAll(func(f *flag.Flag) {
			if v, ok := os.LookupEnv("AZSQL_PROXY_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))); ok {
				s[f.Name] = v
			}
			if f.Changed {
				s[f.Name] = f.Value.String()
			}
		})
		if s.str("instance-connection-name") != "" {
			s["server"] = s["instance-connection-name"]
		}
		engine, _, err := engineForHost(strings.ToLower(s.str("server")))
		if err != nil {
			engine = azureSQL
		}
		if _, ok := s["remote-port"]; !ok {
			s["remote-port"] = engine.port
		}
		if _, ok := s["port"]; !ok {
			s["port"] = engine.port + defaultPorts[engine.port]
			defaultPorts[engine.port]++
		} else if _, ok := r["port"]; !ok || fs.Lookup("port").Changed || os.Getenv("AZSQL_PROXY_PORT") != "" {
			s["port"] = s.num("port") + i
		}
		rows[i] = s
	}
	return rows
}
func setup(s settings) *instance {
	p := &instance{timeout: s.duration("connect-timeout"), idle: s.duration("idle-timeout"), limit: s.num("max-connections")}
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
	if p.timeout == 0 {
		check(fmt.Errorf("positive connect-timeout required"))
	}
	p.address = net.JoinHostPort(s.str("address"), strconv.Itoa(s.num("port")))
	check(validateLocalAuth(s))
	p.host = strings.ToLower(s.str("server"))
	ip := s.str("remote-ip")
	if strings.Contains(p.host, ":") {
		p.host, ip = discover(s)
	}
	engine, _, err := engineForHost(p.host)
	check(err)
	p.engine = engine
	mode := s.str("dns-mode")
	if ip == "" && (mode == "arm" || (s.yes("private-ip") && mode != "local")) {
		if s.str("private-endpoint-id") != "" {
			check(fmt.Errorf("--private-endpoint-id requires subscription:group:server"))
		}
		var err error
		ip, err = privateDNS(p.host, s.str("subscription"))
		check(err)
		slog.Info("Azure Private DNS", "server", p.host, "private_ip", ip)
	}
	target := p.host
	if ip != "" {
		if net.ParseIP(ip) == nil {
			check(bad)
		}
		target = ip
	} else if s.str("dns-mode") == "local" {
		ips, e := net.LookupIP(p.host)
		check(e)
		target = ips[0].String()
	}
	if s.yes("private-ip") && !net.ParseIP(target).IsPrivate() {
		check(fmt.Errorf("private endpoint IP required"))
	}
	p.target = net.JoinHostPort(target, strconv.Itoa(s.num("remote-port")))
	direct := &net.Dialer{}
	if p.engine != azureSQL {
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
	p.dial = direct
	if sock := s.str("socks5"); sock != "" {
		var a *proxy.Auth
		if s.str("socks5-username") != "" {
			a = &proxy.Auth{User: s.str("socks5-username"), Password: secret(s.str("socks5-password-file"))}
		}
		d, e := proxy.SOCKS5("tcp", sock, a, &net.Dialer{})
		check(e)
		p.dial = d.(proxy.ContextDialer)
		p.socksAddress = sock
	}
	if p.engine != azureSQL {
		if s.str("tls-cert") != "" || s.str("tls-key") != "" || s.str("local-password-file") != "" || s.str("local-auth") != "session" || s.str("local-username") != "" {
			check(fmt.Errorf("proxy TLS and local password options apply only to Azure SQL"))
		}
		return p
	}
	if s.yes("auto-entra-authn") {
		cred, e := credential(s.str("credential-source"), s.str("tenant-id"))
		check(e)
		p.auth = &identity{cred: cred}
		p.passwordless = s.str("local-auth") == "passwordless"
	}
	p.local, err = localTLS(s.yes("local-tls"), s.str("address"), s.str("tls-cert"), s.str("tls-key"))
	check(err)
	return p
}

var version = "dev"

func main() {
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
	rows := configs()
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
	var endpoints []listenerStatus
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workers, listeners sync.WaitGroup
	var sessionPassword string
	lookup := startupLookup(azureCLIUserName)
	for _, s := range rows {
		p := setup(s)
		if p.auth != nil {
			slog.Info("Upstream Entra authentication uses the configured credential source independently of the local username", "server", p.host, "credential_source", s.str("credential-source"))
			slog.Debug("Check the effective identity in the connected database with SELECT SUSER_SNAME(), USER_NAME()")
		}
		if doctor || s.yes("run-connection-test") {
			test, cancel := context.WithTimeout(ctx, p.timeout)
			if p.engine != azureSQL {
				c, err := p.dialUpstream(test)
				check(err)
				c.Close()
				slog.Info("upstream TCP reachable", "target", p.target, "engine", p.engine.name)
			} else {
				c, echo, e := p.upstream(test)
				check(e)
				slog.Info("TCP PRELOGIN TLS OK", "server", p.host, "target", p.target)
				if p.auth != nil {
					token, e := p.auth.token(test)
					check(e)
					slog.Info("Entra token OK")
					check(p.probe(c, token, echo))
					slog.Info("SQL LOGINACK OK (server default database)")
				}
				c.Close()
			}
			cancel()
			if doctor {
				l, e := net.Listen("tcp", p.address)
				check(e)
				l.Close()
				slog.Info("local port available", "address", p.address)
				continue
			}
		}
		if p.auth != nil {
			usernameCtx, cancel := context.WithTimeout(ctx, p.timeout)
			var err error
			p.username, err = resolveLocalUsername(usernameCtx, s, lookup)
			cancel()
			check(err)
			p.password, err = localPassword(s, &sessionPassword)
			check(err)
		}
		l, e := net.Listen("tcp", p.address)
		check(e)
		if p.engine == azureSQL && p.local == nil {
			slog.Warn("Local TLS disabled. Credentials and queries are exposed on loopback. Azure TLS remains enabled.")
		}
		slog.Info("listening", "address", l.Addr(), "server", p.host, "engine", p.engine.name)
		if p.passwordless {
			slog.Warn("Passwordless Entra listener. Local processes can use the proxy identity.", "address", l.Addr())
		}
		if p.auth != nil {
			if p.username == "azure" && s.str("local-username") == "" {
				slog.Info("Using fallback local username azure", "address", l.Addr())
			}
			slog.Debug("local Entra login", "address", l.Addr(), "username", p.username)
		}
		endpoints = append(endpoints, listenerStatus{Engine: p.engine.name, Address: l.Addr().String()})
		context.AfterFunc(ctx, func() { l.Close() })
		listeners.Go(func() {
			slots := make(chan struct{}, p.limit)
			for {
				c, e := l.Accept()
				if e != nil {
					return
				}
				total.Add(1)
				select {
				case slots <- struct{}{}:
					workers.Go(func() {
						active.Add(1)
						defer func() { active.Add(-1); <-slots }()
						if e := p.serve(c); e != nil {
							failed.Add(1)
							slog.Error("connection", "error", e)
						}
					})
				default:
					c.Close()
					failed.Add(1)
				}
			}
		})
	}
	if doctor {
		return
	}
	if rest || g.yes("health-check") || g.yes("prometheus") {
		mux := http.NewServeMux()
		if rest {
			mux.HandleFunc("GET /v1/status", statusHandler(endpoints))
		}
		if g.yes("health-check") {
			for _, k := range []string{"/startup", "/readiness", "/liveness"} {
				mux.HandleFunc(k, func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
			}
		}
		if g.yes("prometheus") {
			mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, "azure_sql_proxy_connection_duration_seconds_sum %g\nazure_sql_proxy_connect_latency_seconds_sum %g\n", float64(durationNS.Load())/1e9, float64(latencyNS.Load())/1e9)
				for k, v := range map[string]*atomic.Int64{"token_refresh_total": &refreshes, "token_refresh_errors_total": &refreshErrors, "socks5_errors_total": &socksErrors, "tls_errors_total": &tlsErrors, "connections_active": &active, "connections_total": &total, "connections_failed_total": &failed, "bytes_sent_total": &sent, "bytes_received_total": &received} {
					fmt.Fprintf(w, "azure_sql_proxy_%s %d\n", k, v.Load())
				}
			})
		}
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
