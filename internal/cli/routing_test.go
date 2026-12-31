package cli

import (
	"testing"

	"github.com/spf13/pflag"

	"azure-sql-proxy/internal/azure/discovery"
)

func TestEngineRouting(t *testing.T) {
	for _, engine := range []discovery.Engine{discovery.SQL, discovery.MySQL, discovery.Postgres} {
		host := "sample." + engine.Suffix
		fs := pflag.NewFlagSet("native", pflag.ContinueOnError)
		defaults := registerOptions(fs)
		if err := fs.Parse([]string{host}); err != nil {
			t.Fatal(err)
		}
		s := mergedConfigs(fs, defaults)[0]
		if s.num("port") != engine.Port || s.num("remote-port") != engine.Port {
			t.Fatalf("%s ports: %v", host, s)
		}
	}
}
