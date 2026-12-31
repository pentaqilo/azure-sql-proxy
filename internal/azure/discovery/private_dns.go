package discovery

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

var logicalServer = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func lookupRecord(host string, az azQuery) (string, error) {
	engine, name, err := ForHost(host)
	if err != nil {
		return "", err
	}
	zone := engine.PrivateZone
	groups, err := az("network", "private-dns", "zone", "list", "--query", "[?name=='"+zone+"'].resourceGroup")
	if err != nil {
		return "", fmt.Errorf("Azure Private DNS zone lookup failed; check az login and subscription: %w", err)
	}
	rows := strings.Fields(groups)
	if len(rows) == 0 {
		return "", fmt.Errorf("%w: no visible %s zone", errNoRecord, zone)
	}
	if len(rows) != 1 {
		return "", fmt.Errorf("found %d visible %s zones; select --subscription or specify --remote-ip", len(rows), zone)
	}
	result, err := az("network", "private-dns", "record-set", "a", "show", "--resource-group", rows[0], "--zone-name", zone, "--name", name, "--query", "aRecords[].ipv4Address")
	if err != nil {
		var exit interface{ ExitCode() int }
		if errors.As(err, &exit) && exit.ExitCode() == 3 {
			return "", fmt.Errorf("%w: %s.%s", errNoRecord, name, zone)
		}
		return "", fmt.Errorf("cannot read Azure Private DNS A record %s.%s: %w", name, zone, err)
	}
	addresses := strings.Fields(result)
	if len(addresses) == 0 {
		return "", fmt.Errorf("%w: empty A record for %s", errNoRecord, host)
	}
	if len(addresses) != 1 {
		return "", fmt.Errorf("expected one private IP for %s, got %d; specify --remote-ip", host, len(addresses))
	}
	ip, err := netip.ParseAddr(addresses[0])
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", fmt.Errorf("Azure Private DNS returned no private IPv4 address for %s", host)
	}
	return ip.String(), nil
}

var errNoRecord = errors.New("private DNS record unavailable")
