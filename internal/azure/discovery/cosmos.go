package discovery

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Cosmos reserves separate NIC configurations for the account and its regions.
// Match the requested name and Private Link subresource, never array order.
func cosmosAddress(az azQuery, args []string, host string) (string, error) {
	raw, err := az(append(args, "--query", "ipConfigurations", "--output", "json")...)
	if err != nil {
		return "", fmt.Errorf("read Cosmos DB endpoint NIC: %w", err)
	}
	var configs []struct {
		PrivateIPAddress                string
		PrivateLinkConnectionProperties struct {
			GroupID string
			FQDNs   []string
		}
	}
	if err := json.Unmarshal([]byte(raw), &configs); err != nil {
		return "", fmt.Errorf("decode Cosmos DB endpoint NIC: %w", err)
	}
	var matches []string
	for _, cfg := range configs {
		link := cfg.PrivateLinkConnectionProperties
		if !strings.EqualFold(link.GroupID, "Sql") {
			continue
		}
		for _, fqdn := range link.FQDNs {
			if strings.EqualFold(strings.TrimSuffix(fqdn, "."), host) {
				matches = append(matches, cfg.PrivateIPAddress)
				break
			}
		}
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("expected one Sql NIC configuration matching %s, got %d. Check Private DNS or specify --remote-ip", host, len(matches))
	}
	return matches[0], nil
}
