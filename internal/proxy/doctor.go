package proxy

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"

	"azure-sql-proxy/internal/azure/discovery"
)

func (p *Instance) TestConnection(test context.Context) error {
	if p.Engine != discovery.SQL {
		c, err := p.dialUpstream(test)
		if err != nil {
			return err
		}
		defer c.Close()
		if p.Engine.Protocol == discovery.Gateway {
			conn := tls.Client(c, &tls.Config{ServerName: p.Host, RootCAs: p.Roots, MinVersion: tls.VersionTLS12})
			if err := conn.HandshakeContext(test); err != nil {
				return fmt.Errorf("Cosmos DB gateway TLS: %w", err)
			}
			slog.Info("Cosmos DB gateway TLS verified", "server", p.Host, "target", p.Target, "authentication", "client")
			return nil
		}
		slog.Info("upstream TCP reachable", "target", p.Target, "engine", p.Engine.Name)
	} else {
		c, echo, e := p.upstream(test)
		if e != nil {
			return e
		}
		defer c.Close()
		slog.Info("TCP PRELOGIN TLS OK", "server", p.Host, "target", p.Target)
		if p.Auth != nil {
			token, e := p.Auth.Token(test)
			if e != nil {
				return e
			}
			slog.Info("Entra token OK")
			if err := p.probe(c, token, echo); err != nil {
				return err
			}
			slog.Info("SQL LOGINACK OK (server default database)")
		}
	}
	return nil
}
