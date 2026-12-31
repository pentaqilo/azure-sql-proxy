package discovery

import (
	"fmt"
	"net/netip"
	"strings"
)

func endpointIP(engine Engine, server, name, endpoint, group string, az azQuery) (string, error) {
	resourceType := "Microsoft.Sql/servers"
	if engine == Cosmos {
		resourceType = "Microsoft.DocumentDB/databaseAccounts"
	}
	serverID := strings.Split(server, "/")
	if len(serverID) != 9 || !strings.EqualFold(serverID[8], name) || !strings.EqualFold(serverID[6]+"/"+serverID[7], resourceType) {
		return "", fmt.Errorf("unexpected %s resource ID", resourceType)
	}
	approved, err := az("network", "private-endpoint-connection", "list", "--resource-group", serverID[4], "--name", name, "--type", resourceType, "--query", "[?properties.privateLinkServiceConnectionState.status=='Approved'].properties.privateEndpoint.id")
	if err != nil {
		return "", fmt.Errorf("read approved endpoint connections: %w", err)
	}
	var selected string
	for _, id := range strings.Fields(approved) {
		if group != "" && !inGroup(id, group) {
			continue
		}
		if endpoint != "" && !strings.EqualFold(id, endpoint) {
			continue
		}
		if selected != "" {
			return "", fmt.Errorf("multiple approved endpoints for %s; specify --private-endpoint-id", name)
		}
		selected = id
	}
	if selected == "" {
		return "", fmt.Errorf("no matching approved endpoint for %s; check endpoint approval or set --remote-ip", name)
	}
	show := func(id, kind, cmd, query string) (string, error) {
		parts := strings.Split(id, "/")
		if (group != "" && !inGroup(id, group)) || len(parts) != 9 || !strings.EqualFold(parts[2], serverID[2]) || !strings.EqualFold(parts[6], "Microsoft.Network") || !strings.EqualFold(parts[7], kind) || parts[4] == "" || parts[8] == "" {
			return "", fmt.Errorf("expected a %s resource in the server subscription", kind)
		}
		args := []string{"network", cmd, "show", "--resource-group", parts[4], "--name", parts[8]}
		if engine == Cosmos && cmd == "nic" {
			return cosmosAddress(az, args, name+"."+engine.Suffix)
		}
		result, err := az(append(args, "--query", query)...)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", kind, err)
		}
		rows := strings.Fields(result)
		if len(rows) != 1 {
			return "", fmt.Errorf("expected one result for %s, got %d; specify --remote-ip", kind, len(rows))
		}
		return rows[0], nil
	}
	nic, err := show(selected, "privateEndpoints", "private-endpoint", "networkInterfaces[].id")
	if err != nil {
		return "", err
	}
	addr, err := show(nic, "networkInterfaces", "nic", "ipConfigurations[].privateIPAddress")
	if err != nil {
		return "", err
	}
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return "", fmt.Errorf("endpoint NIC did not return a private IPv4 address")
	}
	return ip.String(), nil
}

func inGroup(id, group string) bool {
	parts := strings.Split(id, "/")
	return len(parts) == 9 && strings.EqualFold(parts[4], group)
}
