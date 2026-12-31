package main

import (
	"fmt"
	"strings"
)

type databaseEngine struct {
	name, suffix, privateZone string
	port                      int
}

var azureSQL = databaseEngine{"azuresql", "database.windows.net", "privatelink.database.windows.net", 1433}
var azureMySQL = databaseEngine{"mysql", "mysql.database.azure.com", "privatelink.mysql.database.azure.com", 3306}
var azurePostgres = databaseEngine{"postgresql", "postgres.database.azure.com", "privatelink.postgres.database.azure.com", 5432}

func engineForHost(host string) (databaseEngine, string, error) {
	for _, engine := range []databaseEngine{azureSQL, azureMySQL, azurePostgres} {
		if name, ok := strings.CutSuffix(host, "."+engine.suffix); ok && logicalServer.MatchString(name) {
			return engine, name, nil
		}
	}
	return databaseEngine{}, "", fmt.Errorf("expected a logical Azure SQL, MySQL or PostgreSQL server FQDN")
}
