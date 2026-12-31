package discovery

import (
	"errors"
	"strings"
	"testing"
)

func TestPrivateDNS(t *testing.T) {
	for _, tc := range []struct{ group, answer, want string }{
		{"rg", "192.168.42.17\n", "192.168.42.17"}, {"rg", "192.0.2.1", ""}, {"rg", "10.0.0.1\n10.0.0.2", ""}, {"rg", "", ""}, {"rg", "bad", ""}, {"rg", "127.0.0.1", ""}, {"rg", "error", ""}, {"", "10.0.0.2", ""}, {"rg1\nrg2", "10.0.0.2", ""},
	} {
		calls := 0
		got, err := lookupRecord("test.database.windows.net", func(args ...string) (string, error) {
			calls++
			if calls == 1 {
				return tc.group, nil
			}
			if !strings.Contains(strings.Join(args, " "), "--resource-group rg --zone-name privatelink.database.windows.net --name test --query") {
				t.Fatal(args)
			}
			if tc.answer == "error" {
				return "", errors.New("denied")
			}
			return tc.answer, nil
		})
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%v: %q, %v", tc, got, err)
		}
	}
}

type missingRecord struct{}

func (missingRecord) Error() string { return "exit status 3" }
func (missingRecord) ExitCode() int { return 3 }

func TestSQLPrivateEndpointDiscovery(t *testing.T) {
	const base = "/subscriptions/sub/resourceGroups/rg/providers/"
	const server = base + "Microsoft.Sql/servers/test"
	const pe = base + "Microsoft.Network/privateEndpoints/endpoint"
	const nic = base + "Microsoft.Network/networkInterfaces/nic"
	const host = "test.database.windows.net"
	const ip = "192.168.42.17"
	for _, tc := range []struct {
		name, selector, approved, nics, ips, want string
	}{
		{"missing record", "", pe, nic, ip, ip},
		{"no approved connection", "", "", nic, ip, ""},
		{"ambiguous", "", pe + "\n" + pe + "2", nic, ip, ""},
		{"explicit", strings.ToUpper(pe), pe + "\n" + pe + "2", nic, ip, ip},
		{"wrong endpoint", pe + "2", pe, nic, ip, ""},
		{"other subscription", "", strings.Replace(pe, "/sub/", "/other/", 1), nic, ip, ""},
		{"multiple NICs", "", pe, nic + "\n" + nic + "2", ip, ""},
		{"multiple IPs", "", pe, nic, ip + "\n192.168.42.18", ""},
		{"public", "", pe, nic, "8.8.8.8", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolvePrivate(host, tc.selector, func(args ...string) (string, error) {
				cmd := strings.Join(args, " ")
				switch {
				case strings.HasPrefix(cmd, "network private-dns"):
					if tc.selector != "" {
						t.Fatal("explicit endpoint queried DNS")
					}
					if args[2] == "zone" {
						return "rg", nil
					}
					return "", missingRecord{}
				case strings.HasPrefix(cmd, "sql server list --query [?name=='test'].id"):
					return server, nil
				case strings.HasPrefix(cmd, "network private-endpoint-connection list --resource-group rg --name test") && strings.Contains(cmd, "status=='Approved'"):
					return tc.approved, nil
				case strings.HasPrefix(cmd, "network private-endpoint show --resource-group rg --name endpoint "):
					return tc.nics, nil
				case strings.HasPrefix(cmd, "network nic show --resource-group rg --name nic "):
					return tc.ips, nil
				}
				t.Fatal(cmd)
				return "", nil
			})
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestPrivateDNSStops(t *testing.T) {
	for _, answer := range []string{"10.0.0.1", "8.8.8.8", "10.0.0.1\n10.0.0.2", "denied"} {
		got, err := resolvePrivate("test.database.windows.net", "", func(args ...string) (string, error) {
			if args[1] != "private-dns" {
				t.Fatal("unexpected fallback", args)
			}
			if args[2] == "zone" {
				return "rg", nil
			}
			if answer == "denied" {
				return "", errors.New("denied")
			}
			return answer, nil
		})
		if answer == "10.0.0.1" {
			if err != nil || got != answer {
				t.Fatal(got, err)
			}
		} else if err == nil {
			t.Fatal(answer)
		}
	}
}

func TestEngineZones(t *testing.T) {
	for _, engine := range []Engine{SQL, MySQL, Postgres, Cosmos} {
		host := "sample." + engine.Suffix
		ip, err := lookupRecord(host, func(args ...string) (string, error) {
			joined := strings.Join(args, " ")
			if !strings.Contains(joined, engine.PrivateZone) {
				t.Fatalf("incorrect zone: %s", joined)
			}
			if strings.Contains(joined, "record-set") {
				if !strings.Contains(joined, "--name sample ") {
					t.Fatalf("incorrect record: %s", joined)
				}
				return "10.1.2.3", nil
			}
			return "dns-group", nil
		})
		if err != nil || ip != "10.1.2.3" {
			t.Fatal(ip, err)
		}
	}
}
