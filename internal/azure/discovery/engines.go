package discovery

import (
	"fmt"
	"strings"
)

type Protocol uint8

const (
	TDS Protocol = iota
	Stream
	Gateway
)

type Engine struct {
	Name, Suffix, PrivateZone string
	Port, LocalPort           int
	Protocol                  Protocol
}

var (
	SQL      = Engine{"azuresql", "database.windows.net", "privatelink.database.windows.net", 1433, 1433, TDS}
	MySQL    = Engine{"mysql", "mysql.database.azure.com", "privatelink.mysql.database.azure.com", 3306, 3306, Stream}
	Postgres = Engine{"postgresql", "postgres.database.azure.com", "privatelink.postgres.database.azure.com", 5432, 5432, Stream}
	Cosmos   = Engine{"cosmos-nosql", "documents.azure.com", "privatelink.documents.azure.com", 443, 18080, Gateway}
	engines  = []Engine{SQL, MySQL, Postgres, Cosmos}
)

func ForHost(host string) (Engine, string, error) {
	for _, engine := range engines {
		if name, ok := strings.CutSuffix(host, "."+engine.Suffix); ok && logicalServer.MatchString(name) {
			return engine, name, nil
		}
	}
	return Engine{}, "", fmt.Errorf("expected a logical Azure SQL, MySQL, PostgreSQL or Cosmos DB for NoSQL FQDN")
}
