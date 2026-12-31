package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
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
	"path/filepath"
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
func (s settings) yes(k string) bool { v, e := strconv.ParseBool(s.str(k)); check(e); return v }
func (s settings) duration(k string) time.Duration {
	v, e := time.ParseDuration(s.str(k))
	check(e)
	if v < 0 {
		check(bad)
	}
	return v
}
func configs() []settings {
	for _, k := range strings.Fields("private-ip auto-entra-authn structured-logs quiet debug-logs run-connection-test health-check prometheus version") {
		flag.Bool(k, false, k)
	}
	for _, k := range strings.Fields("config-file address port remote-port remote-ip private-endpoint-id database subscription tenant-id socks5 socks5-username socks5-password-file dns-mode credential-source local-auth local-password-file tls-cert tls-key max-connections connect-timeout idle-timeout http-address http-port max-sigterm-delay") {
		flag.String(k, "", k)
	}
	flag.Parse()
	if flag.Lookup("version").Value.String() == "true" {
		fmt.Println(version)
		os.Exit(0)
	}
	g := settings{"port": 1433, "address": "127.0.0.1", "remote-port": 1433, "credential-source": "default", "connect-timeout": "15s", "idle-timeout": "0s", "max-connections": 100, "http-address": "127.0.0.1", "http-port": 9090, "max-sigterm-delay": "30s", "dns-mode": "auto", "local-auth": "generated"}
	flag.VisitAll(func(f *flag.Flag) {
		if f.Value.Type() == "bool" {
			g[f.Name] = false
		}
	})
	file := flag.Lookup("config-file").Value.String()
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
	if flag.NArg() > 0 {
		rows = nil
		delete(g, "instance-connection-name")
		for _, arg := range flag.Args() {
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
	for i, r := range rows {
		s := settings{}
		for k, v := range g {
			s[k] = v
		}
		for k, v := range r {
			s[k] = v
		}
		flag.VisitAll(func(f *flag.Flag) {
			if v, ok := os.LookupEnv("AZSQL_PROXY_" + strings.ToUpper(strings.ReplaceAll(f.Name, "-", "_"))); ok {
				s[f.Name] = v
			}
			if f.Changed {
				s[f.Name] = f.Value.String()
			}
		})
		if _, ok := r["port"]; !ok || flag.Lookup("port").Changed || os.Getenv("AZSQL_PROXY_PORT") != "" {
			s["port"] = s.num("port") + i
		}
		if s.str("instance-connection-name") != "" {
			s["server"] = s["instance-connection-name"]
		}
		rows[i] = s
	}
	return rows
}
func setup(s settings) *instance {
	p := &instance{timeout: s.duration("connect-timeout"), idle: s.duration("idle-timeout"), db: s.str("database"), limit: s.num("max-connections")}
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
	if s.str("local-auth") != "generated" && !(s.str("local-auth") == "file" && s.str("local-password-file") != "") {
		check(fmt.Errorf("use generated or file authentication"))
	}
	if s.str("socks5-username") != "" && s.str("socks5-password-file") == "" {
		check(fmt.Errorf("SOCKS5 password file required"))
	}
	if p.timeout == 0 {
		check(fmt.Errorf("positive connect-timeout required"))
	}
	p.address = net.JoinHostPort(s.str("address"), strconv.Itoa(s.num("port")))
	p.host = strings.ToLower(s.str("server"))
	ip := s.str("remote-ip")
	if strings.Contains(p.host, ":") {
		p.host, ip = discover(s)
	}
	if !strings.HasSuffix(p.host, ".database.windows.net") {
		check(fmt.Errorf("Azure SQL FQDN required"))
	}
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
	p.dial = &net.Dialer{}
	if sock := s.str("socks5"); sock != "" {
		var a *proxy.Auth
		if s.str("socks5-username") != "" {
			a = &proxy.Auth{User: s.str("socks5-username"), Password: secret(s.str("socks5-password-file"))}
		}
		d, e := proxy.SOCKS5("tcp", sock, a, &net.Dialer{})
		check(e)
		p.dial = d.(proxy.ContextDialer)
	}
	if s.yes("auto-entra-authn") {
		cred, e := credential(s.str("credential-source"), s.str("tenant-id"))
		check(e)
		p.auth = &identity{cred: cred}
		p.password = secret(s.str("local-password-file"))
	}
	crt, key := s.str("tls-cert"), s.str("tls-key")
	managed := crt == "" && key == ""
	if managed {
		cert("init")
		crt, key = dir+"/server.pem", dir+"/server.key"
	}
	pair, e := tls.LoadX509KeyPair(crt, key)
	check(e)
	if managed {
		if pair.Leaf == nil {
			pair.Leaf, e = x509.ParseCertificate(pair.Certificate[0])
			check(e)
		}
		ca := filepath.Join(dir, "ca.pem")
		check(verifyLocalCertificate(pair, ca))
		slog.Info("local TLS ready", "ca", ca, "expires", pair.Leaf.NotAfter)
	}
	p.local = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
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
	state()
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workers, listeners sync.WaitGroup
	for _, s := range rows {
		p := setup(s)
		if doctor || s.yes("run-connection-test") {
			test, cancel := context.WithTimeout(ctx, p.timeout)
			c, echo, e := p.upstream(test)
			check(e)
			slog.Info("TCP PRELOGIN TLS OK", "server", p.host, "target", p.target)
			if p.auth != nil {
				token, e := p.auth.token(test)
				check(e)
				slog.Info("Entra token OK")
				check(p.probe(c, token, echo))
				slog.Info("SQL LOGINACK OK", "database", p.db)
			}
			c.Close()
			cancel()
			if doctor {
				l, e := net.Listen("tcp", p.address)
				check(e)
				l.Close()
				slog.Info("local port available", "address", p.address)
				continue
			}
		}
		l, e := net.Listen("tcp", p.address)
		check(e)
		slog.Info("listening", "address", l.Addr(), "server", p.host, "state", dir)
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
	if g.yes("health-check") || g.yes("prometheus") {
		mux := http.NewServeMux()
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
