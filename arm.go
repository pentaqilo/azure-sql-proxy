package main

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

func discover(s settings) (string, string) {
	a := strings.Split(s.str("server"), ":")
	if len(a) != 3 {
		check(fmt.Errorf("expected subscription:group:server"))
	}
	sub, rg, name := a[0], a[1], a[2]
	if s.str("subscription") != "" {
		sub = s.str("subscription")
	}
	for _, v := range []string{rg, name} {
		if !regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$").MatchString(v) {
			check(bad)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	az := func(args ...string) string {
		args = append(args, "--subscription", sub, "-g", rg, "-o", "tsv")
		b, e := exec.CommandContext(ctx, "az", args...).Output()
		check(e)
		return strings.TrimSpace(string(b))
	}
	host := az("sql", "server", "show", "-n", name, "--query", "fullyQualifiedDomainName")
	ip := s.str("remote-ip")
	if ip != "" || (!s.yes("private-ip") && s.str("dns-mode") != "arm") {
		return host, ip
	}
	id := az("sql", "server", "show", "-n", name, "--query", "id")
	list := az("network", "private-endpoint", "list", "--query", "[?privateLinkServiceConnections[0].privateLinkServiceId=='"+id+"' && privateLinkServiceConnections[0].privateLinkServiceConnectionState.status=='Approved'].[id,networkInterfaces[0].id]")
	nic := ""
	for _, row := range strings.Split(list, "\n") {
		f := strings.Fields(row)
		if len(f) != 2 {
			continue
		}
		if v := s.str("private-endpoint-id"); v != "" && !strings.EqualFold(v, f[0]) {
			continue
		}
		if nic != "" {
			check(fmt.Errorf("select --private-endpoint-id"))
		}
		nic = f[1]
	}
	prefix := strings.Split(id, "/providers/")[0] + "/providers/Microsoft.Network/networkInterfaces/"
	if !strings.HasPrefix(strings.ToLower(nic), strings.ToLower(prefix)) {
		check(fmt.Errorf("no approved endpoint NIC in requested group"))
	}
	return host, az("network", "nic", "show", "-n", nic[len(prefix):], "--query", "ipConfigurations[0].privateIPAddress")
}
