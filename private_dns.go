package main

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var logicalServer = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// Resolve before SOCKS CONNECT so the destination can be checked locally.
func privateDNS(host, subscription string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return lookupRecord(host, func(args ...string) (string, error) {
		args = append(args, "--only-show-errors", "--output", "tsv")
		if subscription != "" {
			args = append(args, "--subscription", subscription)
		}
		out, err := exec.CommandContext(ctx, "az", args...).Output()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return string(out), err
	})
}

func lookupRecord(host string, az func(...string) (string, error)) (string, error) {
	engine, name, err := engineForHost(host)
	if err != nil {
		return "", err
	}
	zone := engine.privateZone
	groups, err := az("network", "private-dns", "zone", "list", "--query", "[?name=='"+zone+"'].resourceGroup")
	if err != nil {
		return "", fmt.Errorf("Azure Private DNS zone lookup failed; check az login and subscription: %w", err)
	}
	rows := strings.Fields(groups)
	if len(rows) != 1 {
		return "", fmt.Errorf("found %d visible %s zones; select --subscription or specify --remote-ip", len(rows), zone)
	}
	result, err := az("network", "private-dns", "record-set", "a", "show", "--resource-group", rows[0], "--zone-name", zone, "--name", name, "--query", "aRecords[].ipv4Address")
	if err != nil {
		return "", fmt.Errorf("cannot read Azure Private DNS A record %s.%s: %w", name, zone, err)
	}
	addresses := strings.Fields(result)
	if len(addresses) != 1 {
		return "", fmt.Errorf("expected one private IP for %s, got %d; specify --remote-ip", host, len(addresses))
	}
	ip, err := netip.ParseAddr(addresses[0])
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", fmt.Errorf("Azure Private DNS returned no private IPv4 address for %s", host)
	}
	return ip.String(), nil
}
