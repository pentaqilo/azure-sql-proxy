package cli

import (
	"testing"

	"github.com/spf13/pflag"

	"azure-sql-proxy/internal/azure/discovery"
)

func TestEngineRouting(t *testing.T) {
	for _, engine := range []discovery.Engine{discovery.SQL, discovery.MySQL, discovery.Postgres, discovery.Cosmos} {
		host := "sample." + engine.Suffix
		fs := pflag.NewFlagSet("native", pflag.ContinueOnError)
		defaults := registerOptions(fs)
		if err := fs.Parse([]string{host}); err != nil {
			t.Fatal(err)
		}
		s := mergedConfigs(fs, defaults)[0]
		if s.num("port") != engine.LocalPort || s.num("remote-port") != engine.Port {
			t.Fatalf("%s ports: %v", host, s)
		}
	}
}

func TestCosmosOptions(t *testing.T) {
	for _, key := range sqlOptions {
		if err := validateGateway(settings{"address": "127.0.0.1", key: "test"}); err == nil {
			t.Fatal(key)
		}
	}
	for _, s := range []settings{
		{"address": "0.0.0.0"}, {"address": "localhost"}, {"address": "::1", "remote-port": "8443"},
		{"address": "127.0.0.1", "private-endpoint-id": "endpoint", "private-ip": true, "remote-ip": "10.0.0.1"},
	} {
		if validateGateway(s) == nil {
			t.Fatal(s)
		}
	}
	if err := validateGateway(settings{"address": "::1", "remote-port": "443"}); err != nil {
		t.Fatal(err)
	}
}

func TestCosmosStartup(t *testing.T) {
	fs := pflag.NewFlagSet("cosmos", pflag.ContinueOnError)
	defaults := registerOptions(fs)
	if err := fs.Parse([]string{"sample.documents.azure.com", "--private-ip", "--remote-ip", "10.1.2.3", "--socks5", "127.0.0.1:1055"}); err != nil {
		t.Fatal(err)
	}
	s := mergedConfigs(fs, defaults)[0]
	p := setup(t.Context(), s)
	if p.Target != "10.1.2.3:443" || p.Host != "sample.documents.azure.com" || p.Address != "127.0.0.1:18080" || p.Engine.Protocol != discovery.Gateway || p.Auth != nil || p.Local != nil || p.Passwordless || p.SocksAddress != "127.0.0.1:1055" {
		t.Fatal("unexpected gateway configuration")
	}
}
