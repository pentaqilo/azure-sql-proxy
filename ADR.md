# TDS session boundary

Each local connection owns a separate upstream connection. Transport routing is independent of the SQL server identity. The private endpoint IP can change without changing the logical hostname used in TLS and LOGIN7.

The [Microsoft Go driver](https://github.com/microsoft/go-mssqldb) is a client. Its internal login structures are unsuitable as a public server API. The localhost listener uses an in-memory certificate by default. Explicit plaintext mode is restricted to loopback and negotiates ENCRYPT_NOT_SUP. Upstream TLS remains mandatory. The proxy implements the initial [MS-TDS](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tds/) exchange and relays the stream after LOGINACK. It does not interpret SQL statements.

For Entra authentication the proxy validates a local password, constructs a new LOGIN7 with FEDAUTH, and removes the FEDAUTH acknowledgement from the downstream response. Azure Identity obtains tokens for new sessions. The proxy declines routing changes because a redirected host would require separate authorization and certificate validation.

The local integration test uses the [Microsoft JDBC driver](https://github.com/microsoft/mssql-jdbc) against a simulated upstream. It exercises TLS, credential replacement and a simple result set. It cannot verify Azure permissions or the complete protocol.

## Recommended repository structure

Keep the executable at the module root so `go build .`, the Dockerfile and release tooling continue to work. Move implementation packages under `internal/`. The root `main` should assemble the dependencies, run the command, and translate its final error into an exit status. This is the target structure for the redesign.

```text
main.go                       Executable entry point and dependency wiring
internal/
  cli/                        Flags, help, doctor, and certificate commands
  config/                     Typed settings, precedence, validation, and port allocation
  proxy/                      Listener lifecycle, limits, session supervision, and draining
  azure/
    discovery/                Resource discovery, Private DNS, and endpoint refresh
    identity/                 Entra credential sources and token refresh
  transport/                  Direct and SOCKS5 dialing, TCP relay, and timeouts
  tds/                        PRELOGIN, TLS framing, LOGIN7, FEDAUTH, and Azure SQL adapter
  localtls/                   In-memory TLS and explicit certificate management
  status/                     Health checks, connection metrics, and loopback REST
tests/                        JDBC harness and cross-component integration tests
examples/                     Public CLI and configuration examples
```

MySQL and PostgreSQL use the shared TCP relay. Add an engine package only when the proxy needs to interpret that engine's protocol. Native clients handle authentication and verify the Azure hostname over end-to-end TLS. The TDS adapter owns the two TLS sessions and Azure SQL login exchange. Private DNS resolution changes the dial address while preserving the original server name.

This layout follows the [Cloud SQL Auth Proxy](https://github.com/GoogleCloudPlatform/cloud-sql-proxy/blob/b534fb9072234ac257bf3dfe8e6d178d5d3413da/internal/proxy/proxy.go) and [Go Connector](https://github.com/GoogleCloudPlatform/cloud-sql-go-connector/tree/v1.27.4) separation of process lifecycle from cloud connectivity, within a single Go module.

### Dependency direction

```mermaid
flowchart TD
    Main["main and CLI"] --> Config["Validated configuration"]
    Main --> Server["Proxy lifecycle"]
    Main --> Discovery["Azure discovery and identity"]
    Main --> Status["HTTP health, metrics and status"]
    Server --> Native["Native TCP sessions"]
    Server --> TDS["Azure SQL TDS sessions"]
    Native --> Transport["Direct and SOCKS5 transport"]
    TDS --> Transport
    TDS --> LocalTLS["Local TLS"]
    Discovery -.->|"Endpoint resolver and token provider"| Server
    Status -.->|"Read-only state snapshot"| Server
```

Define small interfaces where they are consumed. The proxy needs a context-aware endpoint resolver and session handler. TDS needs a token provider. Transport implements context-aware dialing without depending on the CLI, configuration files, or Azure SDK. The HTTP handler reads listener state and counters without owning connections or calling Azure. Use concrete types for the remaining package boundaries.

### Migration order

| Step | Move and improve | Acceptance criteria |
|---|---|---|
| 1. Configuration | Pull flag registration and precedence out of `main.go`. Parse into a typed configuration and validate the complete listener set. Centralize engine defaults and reserve explicitly assigned ports before allocating automatic ones. | Existing CLI, environment variables, YAML, JSON, and TOML produce equivalent effective settings. Invalid combinations and duplicate binds produce clear startup errors. |
| 2. Lifecycle and status | Extract one supervisor that binds listeners, accepts connections, enforces limits, and drains on shutdown. Give status handlers a read-only snapshot. | Readiness follows successful listener startup and drops during drain or listener failure. A failed bind cleans up the listeners already opened. Tests cover saturation, accept failures, and shutdown with active sessions. |
| 3. Transport and TDS | Move direct and SOCKS5 dialing and stream relay into transport. Move `wire.go` and the TDS portions of `proxy.go` into `internal/tds`. Keep native pass-through and Azure SQL as separate session handlers. | Existing SQL, MySQL and PostgreSQL paths pass integration tests. Plaintext local TDS remains loopback-only. Tests cover certificate verification, client-first and server-first negotiation, and half-closes through SOCKS5. |
| 4. Azure connector | Move ARM and Private DNS resolution into discovery. Introduce a context-aware Azure SDK implementation behind the resolver. Move shared Entra refresh into identity, keyed by credential source, tenant, and scope. | Refresh and retries are bounded. Concurrent callers share refresh work and can cancel independently. Private routing keeps its private-address requirement. Explicit IP overrides work without Azure CLI. |
| 5. Release validation | Add disposable MySQL and PostgreSQL integration targets and a small authorized live Azure test matrix. Preserve public binaries, Docker entry points and release asset names. | Native clients execute a query with verified TLS. Azure SQL tests cover SQL auth and Entra with a named database. Published platform binaries and images pass smoke tests. |

Package tests should live beside their implementation. Store protocol fixtures under the owning package's `testdata/` directory, and keep deployment-specific files in ignored `private/`. When extracting packages, extend the Docker build context allowlist to include `internal/` and verify the same root build target in CI and GoReleaser.
