package discovery

import (
	"strings"
	"testing"
)

func TestExplicitRoute(t *testing.T) {
	const host = "test.database.windows.net"
	for _, tc := range []struct {
		ip          string
		private, ok bool
	}{
		{"", false, true}, {"192.0.2.1", false, true}, {"192.0.2.1", true, false}, {"10.1.2.3", true, true}, {"invalid", false, false},
	} {
		route, err := Resolve(t.Context(), Request{Server: host, Private: tc.private, RemoteIP: tc.ip})
		if (err == nil) != tc.ok || (tc.ok && (route.Host != host || route.IP != tc.ip)) {
			t.Fatalf("%v: %v %v", tc, route, err)
		}
	}
}

func TestScopedDiscovery(t *testing.T) {
	const base = "/subscriptions/sub/resourceGroups/rg/providers/"
	const pe = base + "Microsoft.Network/privateEndpoints/endpoint"
	const nic = base + "Microsoft.Network/networkInterfaces/nic"
	for _, tc := range []struct {
		endpoint, nic string
		ok            bool
	}{
		{pe, nic, true}, {strings.Replace(pe, "/rg/", "/other/", 1), nic, false}, {pe, strings.Replace(nic, "/rg/", "/other/", 1), false},
	} {
		route, err := resolve(Request{Server: "sub:rg:test", Private: true}, func(sub string) azQuery {
			if sub != "sub" {
				t.Fatal(sub)
			}
			return func(args ...string) (string, error) {
				cmd := strings.Join(args, " ")
				if !strings.Contains(cmd, "--resource-group rg ") {
					t.Fatalf("unscoped call %s", cmd)
				}
				switch args[1] {
				case "server":
					return base + "Microsoft.Sql/servers/test", nil
				case "private-endpoint-connection":
					return tc.endpoint, nil
				case "private-endpoint":
					return tc.nic, nil
				case "nic":
					return "10.1.2.3", nil
				}
				t.Fatal(cmd)
				return "", nil
			}
		})
		if (err == nil) != tc.ok || (tc.ok && (route.Host != "test.database.windows.net" || route.IP != "10.1.2.3")) {
			t.Fatalf("%v: %v %v", tc, route, err)
		}
	}
}
