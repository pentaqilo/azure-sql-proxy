package cli

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	flag "github.com/spf13/pflag"
	"go.yaml.in/yaml/v3"

	"azure-sql-proxy/internal/azure/discovery"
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
		check(fmt.Errorf("invalid value for --%s", k))
	}
	return v
}

func configs(version string) []settings {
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
	// Preserve the distinction between defaults and explicitly supplied SQL
	// flags until we know the engine for each listener.
	sqlDefaults := settings{}
	for _, key := range sqlOptions {
		sqlDefaults[key] = g[key]
		delete(g, key)
	}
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
		engine, _, err := discovery.ForHost(strings.ToLower(s.str("server")))
		if err != nil {
			engine = discovery.SQL
		}
		if engine == discovery.Cosmos {
			check(validateGateway(s))
		} else {
			for key, value := range sqlDefaults {
				if _, explicit := s[key]; !explicit && key != "local-auth" {
					s[key] = value
				}
			}
			if _, explicit := s["local-auth"]; !explicit {
				s["local-auth"] = defaultLocalAuth(s, engine == discovery.SQL && s.yes("auto-entra-authn"))
			}
		}
		if _, ok := s["remote-port"]; !ok {
			s["remote-port"] = engine.Port
		}
		if _, ok := s["port"]; !ok {
			s["port"] = engine.LocalPort + defaultPorts[engine.LocalPort]
			defaultPorts[engine.LocalPort]++
		} else if _, ok := r["port"]; !ok || fs.Lookup("port").Changed || os.Getenv("AZSQL_PROXY_PORT") != "" {
			s["port"] = s.num("port") + i
		}
		rows[i] = s
	}
	return rows
}
