# TDS session boundary

Each local connection owns a separate upstream connection. Transport routing is independent of the SQL server identity. The private endpoint IP can change without changing the logical hostname used in TLS and LOGIN7.

The [Microsoft Go driver](https://github.com/microsoft/go-mssqldb) is a client. Its internal login structures are unsuitable as a public server API. The localhost listener uses an in-memory certificate by default. Explicit plaintext mode is restricted to loopback and negotiates ENCRYPT_NOT_SUP. Upstream TLS remains mandatory. The proxy implements the initial [MS-TDS](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tds/) exchange and relays the stream after LOGINACK. It does not interpret SQL statements.

For Entra authentication the proxy checks the local username and any configured password, constructs a new LOGIN7 with FEDAUTH, and removes the FEDAUTH acknowledgement from the downstream response. Azure Identity obtains tokens for new sessions. The proxy declines routing changes because a redirected host would require separate authorization and certificate validation.

The local integration test uses the [Microsoft JDBC driver](https://github.com/microsoft/mssql-jdbc) against a simulated upstream. It exercises TLS, credential replacement and a simple result set. It cannot verify Azure permissions or the complete protocol.

## Repository structure

The module root remains the build target for Go, Docker and GoReleaser. Tests live next to the code they exercise. The JDBC harness lives in `tests/Local.java`.

| Path | Responsibility |
|---|---|
| `main.go` | Pass the linker-supplied version to the command. |
| `internal/cli` | Parse flags and configuration, validate settings, prepare credentials and certificates, and coordinate startup and shutdown. |
| `internal/azure/discovery` | Resolve a typed request into a logical host, engine and optional IP. Check Private DNS, endpoint approval and resource scope. |
| `internal/azure/identity` | Construct non-interactive Azure credentials, cache database tokens and refresh them on demand. |
| `internal/proxy` | Accept clients, enforce connection and login limits, run connection checks and coordinate native and Azure SQL sessions. |
| `internal/gateway` | Accept bounded HTTP CONNECT requests for the configured Cosmos DB account on port 443 and relay the SDK TLS stream. |
| `internal/transport` | Dial directly or through SOCKS5 and relay streams with idle timeouts and TCP half-close support. |
| `internal/tds` | Encode and parse TDS frames, TLS negotiation, LOGIN7 and FEDAUTH responses. |
| `internal/localtls` | Generate temporary and persistent certificates and load local TLS settings. |
| `internal/metrics` | Maintain process-wide atomic counters. |
| `internal/status` | Serve health, metrics and loopback status routes. |

### Dependency boundaries

The CLI assembles each listener. Discovery returns a route before a session starts. The session uses the logical hostname for TLS and the resolved address for transport. A typed request keeps CLI flag names and configuration files out of discovery. Its query function lets tests simulate Azure responses without credentials.

The proxy consumes a one-method `TokenProvider` interface and a context-aware dialer. The Azure identity package implements token acquisition. JDBC tests provide a fake token and a simulated upstream. MySQL and PostgreSQL use the same transport and bypass TDS. Cosmos DB for NoSQL uses a fixed CONNECT target. The SDK keeps the original hostname and owns authentication. The proxy uses its own verified TLS handshake only for diagnostics. Status handlers take a listener snapshot and read counters without accessing credentials.

### Verification

Run `go test -race ./...` from the repository root. See the [development instructions](README.md#development) for JDBC and opt-in live tests. The Docker context includes the internal Go packages and excludes local deployment files. The release target stays at the module root.
