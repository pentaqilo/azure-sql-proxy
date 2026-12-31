package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Request struct {
	Server, Subscription, Endpoint, RemoteIP, Mode string
	Private                                        bool
}

// Route keeps TLS identity separate from the optional dial address.
type Route struct {
	Host, IP string
	Engine   Engine
}

func Resolve(ctx context.Context, r Request) (Route, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	route, err := resolve(r, func(subscription string) azQuery {
		return func(args ...string) (string, error) {
			args = append(args, "--only-show-errors")
			if !slices.Contains(args, "--output") {
				args = append(args, "--output", "tsv")
			}
			if subscription != "" {
				args = append(args, "--subscription", subscription)
			}
			out, err := exec.CommandContext(ctx, "az", args...).Output()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return string(out), err
		}
	})
	if err != nil {
		return Route{}, err
	}
	if route.IP == "" && r.Mode == "local" {
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, route.Host)
		if err != nil {
			return Route{}, err
		}
		if len(ips) == 0 {
			return Route{}, fmt.Errorf("no addresses for %s", route.Host)
		}
		route.IP = ips[0].IP.String()
	}
	if route.IP != "" && net.ParseIP(route.IP) == nil {
		return Route{}, fmt.Errorf("invalid --remote-ip")
	}
	if r.Private && !net.ParseIP(route.IP).IsPrivate() {
		return Route{}, fmt.Errorf("private endpoint IP required")
	}
	return route, nil
}

var groupName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$")

func resolve(r Request, query func(string) azQuery) (Route, error) {
	host := strings.ToLower(r.Server)
	group := ""
	if strings.Contains(host, ":") {
		parts := strings.Split(r.Server, ":")
		if len(parts) != 3 || parts[0] == "" || !groupName.MatchString(parts[1]) || !logicalServer.MatchString(strings.ToLower(parts[2])) {
			return Route{}, fmt.Errorf("expected subscription:group:server")
		}
		if r.Subscription == "" {
			r.Subscription = parts[0]
		}
		group = parts[1]
		host = strings.ToLower(parts[2]) + "." + SQL.Suffix
	}
	az := query(r.Subscription)
	engine, name, err := ForHost(host)
	if err != nil {
		return Route{}, err
	}
	route := Route{Host: host, Engine: engine, IP: r.RemoteIP}
	if group != "" {
		id, err := az("sql", "server", "show", "--resource-group", group, "--name", name, "--query", "id")
		if err != nil {
			return Route{}, fmt.Errorf("read Azure SQL server: %w", err)
		}
		id = strings.TrimSpace(id)
		if !inGroup(id, group) {
			return Route{}, fmt.Errorf("expected Azure SQL server in requested resource group")
		}
		if r.RemoteIP == "" && (r.Private || r.Mode == "arm") {
			route.IP, err = endpointIP(SQL, id, name, r.Endpoint, group, az)
		}
		return route, err
	}
	if r.RemoteIP == "" && (r.Mode == "arm" || (r.Private && r.Mode != "local")) {
		route.IP, err = resolvePrivate(host, r.Endpoint, az)
	}
	return route, err
}

type azQuery func(...string) (string, error)

func resolvePrivate(host, endpoint string, az azQuery) (string, error) {
	engine, name, err := ForHost(host)
	if err != nil {
		return "", err
	}
	if endpoint == "" {
		ip, err := lookupRecord(host, az)
		if (engine != SQL && engine != Cosmos) || !errors.Is(err, errNoRecord) {
			return ip, err
		}
		slog.Debug("Trying Private Endpoint discovery", "engine", engine.Name, "reason", err)
	} else if engine != SQL && engine != Cosmos {
		return "", fmt.Errorf("--private-endpoint-id requires Azure SQL or Cosmos DB")
	}
	command := []string{"sql", "server", "list"}
	if engine == Cosmos {
		command = []string{"cosmosdb", "list"}
	}
	server, err := az(append(command, "--query", "[?name=='"+name+"'].id")...)
	if err != nil {
		return "", fmt.Errorf("list %s resources: %w", engine.Name, err)
	}
	ids := strings.Fields(server)
	if len(ids) != 1 {
		return "", fmt.Errorf("expected one Azure resource for %s, found %d; check --subscription or set --remote-ip", host, len(ids))
	}
	return endpointIP(engine, ids[0], name, endpoint, "", az)
}
