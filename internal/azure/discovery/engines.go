package discovery

import (
	"fmt"
	"strings"
)

type Engine struct {
	Name, Suffix, PrivateZone string
	Port                      int
}

var SQL = Engine{"azuresql", "database.windows.net", "privatelink.database.windows.net", 1433}
var MySQL = Engine{"mysql", "mysql.database.azure.com", "privatelink.mysql.database.azure.com", 3306}
var Postgres = Engine{"postgresql", "postgres.database.azure.com", "privatelink.postgres.database.azure.com", 5432}

func ForHost(host string) (Engine, string, error) {
	for _, engine := range []Engine{SQL, MySQL, Postgres} {
		if name, ok := strings.CutSuffix(host, "."+engine.Suffix); ok && logicalServer.MatchString(name) {
			return engine, name, nil
		}
	}
	return Engine{}, "", fmt.Errorf("expected a logical Azure SQL, MySQL or PostgreSQL server FQDN")
}
