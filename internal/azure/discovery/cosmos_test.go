package discovery

import (
	"strings"
	"testing"
)

func TestCosmosPrivateEndpoint(t *testing.T) {
	const base = "/subscriptions/sub/resourceGroups/rg/providers/"
	const pe = base + "Microsoft.Network/privateEndpoints/endpoint"
	const region = `{"privateIPAddress":"10.0.0.8","privateLinkConnectionProperties":{"groupId":"Sql","fqdns":["sample-eastus.documents.azure.com"]}}`
	const global = `{"privateIPAddress":"10.0.0.7","privateLinkConnectionProperties":{"groupId":"Sql","fqdns":["SAMPLE.documents.azure.com"]}}`
	for _, tc := range []struct{ name, selector, configs, want string }{
		{"no DNS", "", region + "," + global, "10.0.0.7"},
		{"explicit endpoint", pe, global + "," + region, "10.0.0.7"},
		{"wrong endpoint", pe + "2", global, ""},
		{"regional only", "", region, ""},
		{"wrong API", "", strings.Replace(global, "Sql", "MongoDB", 1), ""},
		{"two global addresses", "", global + "," + global, ""},
		{"public IP", "", strings.Replace(global, "10.0.0.7", "192.0.2.1", 1), ""},
		{"metadata missing", "", "{}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolvePrivate("sample.documents.azure.com", tc.selector, func(args ...string) (string, error) {
				cmd := strings.Join(args, " ")
				switch {
				case strings.HasPrefix(cmd, "network private-dns zone list"):
					if tc.selector != "" || !strings.Contains(cmd, Cosmos.PrivateZone) {
						t.Fatal(cmd)
					}
					return "", nil
				case strings.HasPrefix(cmd, "cosmosdb list"):
					return base + "Microsoft.DocumentDB/databaseAccounts/sample", nil
				case strings.HasPrefix(cmd, "network private-endpoint-connection list"):
					if !strings.Contains(cmd, "Microsoft.DocumentDB/databaseAccounts") || !strings.Contains(cmd, "status=='Approved'") {
						t.Fatal(cmd)
					}
					return pe, nil
				case strings.HasPrefix(cmd, "network private-endpoint show"):
					return base + "Microsoft.Network/networkInterfaces/nic", nil
				case strings.HasPrefix(cmd, "network nic show") && strings.HasSuffix(cmd, "--query ipConfigurations --output json"):
					return "[" + tc.configs + "]", nil
				}
				t.Fatal(cmd)
				return "", nil
			})
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("got %q %v", got, err)
			}
		})
	}
}
