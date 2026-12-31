# Azure SQL Proxy

A local TCP proxy for Azure SQL Database written in Go. It accepts a SQL client connection over TLS and opens a separate, certificate-verified TLS session to Azure SQL. It can replace local credentials with a Microsoft Entra access token and reach a private endpoint through SOCKS5.

**Experimental.** The integration test uses Microsoft JDBC and a simulated TDS server. Successful authentication and query execution against a live Azure SQL database still need verification. This is an independent project.

## Downloads

Choose a ZIP or tar.gz archive from the [latest release](https://github.com/pentaqilo/azure-sql-proxy/releases/latest). For macOS, use `darwin_arm64` on Apple silicon and `darwin_amd64` on Intel. Linux builds support AMD64 and ARM64. For Windows, use `windows_amd64`. Verify the archive against `SHA256SUMS` before extracting it. Prebuilt binaries do not require Go.

## Build and run

Install Go matching [go.mod](go.mod). For the example below, install Azure CLI and sign in with an identity that has access **inside the database**. Azure resource management roles alone do not grant SQL access.

```sh
go build -trimpath -o azure-sql-proxy .
az login
./azure-sql-proxy example-sql.database.windows.net \
  --port 11433 \
  --auto-entra-authn --credential-source azure-cli
```

Replace the example hostname. Select the database in your SQL client. On Windows build with `go build -o azure-sql-proxy.exe .` and run `.\azure-sql-proxy.exe` from PowerShell. Use one line for the arguments.

### Connect a SQL client

Start the proxy directly. On first launch it generates a local CA, server certificate and key automatically. Subsequent launches reuse them. The startup log shows the CA path, certificate expiry and state directory. In Entra mode it also creates a random password. By default this is the user configuration directory under `azure-sql-proxy`. Set `AZSQL_PROXY_HOME` to choose another private directory.

| Client setting | Value |
|---|---|
| Server | localhost |
| Port | 11433 |
| Database | example-db |
| Authentication | SQL Server Authentication |
| Username in Entra mode | azure |
| Password in Entra mode | Contents of the file `password` in the state directory |
| Encryption | Enabled |
| Trust server certificate | Disabled |

Trust the generated `ca.pem` once in each client. The proxy leaves system trust settings unchanged. For JDBC, run the following in the state directory, verify the certificate and configure the driver with the resulting trust store, type PKCS12 and the password you choose.

```sh
keytool -importcert -alias azure-sql-proxy -file ca.pem -keystore proxy.p12 -storetype PKCS12
```

Keep the listener on loopback. Anyone with the local password can use the configured Azure identity. The proxy forwards the database selected by the client. If the client omits it, the server chooses its default. Use separate password files for different trust boundaries. Protect the state directory and never commit it. Running `cert rotate` replaces the CA and server credentials. Restart the proxy and update client trust afterwards.

## Routing and authentication

- For private routing add `--private-ip`. For a logical FQDN the proxy reads the A record in Azure Private DNS via Azure CLI at startup. It expects one visible SQL private DNS zone and one private IPv4 address. Use `--subscription` to choose the subscription. Discovery fails closed.
- Add `--socks5 127.0.0.1:1080` to route SQL traffic via SOCKS5. The proxy retains the logical FQDN for TLS verification and LOGIN7. Azure CLI and token requests use their own network connections.
- Supply `--remote-ip` to skip DNS discovery for a logical FQDN. With `--dns-mode local` the local resolver supplies the address. Resource identifiers of the form `subscription:resource-group:server` use Azure CLI for discovery in the specified group.
- Without `--auto-entra-authn`, use SQL credentials for the remote server. In Entra mode the supported credential source names are `default`, `azure-cli`, `environment`, `managed-identity`, `workload-identity`, `interactive` and `device-code`. Support for individual sources has not been validated in every environment.
- Run `doctor` before the server argument with the same options to check transport and TLS. In Entra mode it tries to log in to the server default database. This can fail for a user with access only to a specific database. Test that database directly with your SQL client.

## Configuration

Copy [examples/config.yaml](examples/config.yaml) to a private location and use `--config-file path/to/config.yaml`. YAML, JSON and TOML are accepted. Flags override environment variables such as `AZSQL_PROXY_PORT`, followed by per-instance settings, global settings and defaults. Multiple positional servers use consecutive ports.

Use `--health-check` for `/startup`, `/readiness` and `/liveness`. These report process health. Use `--prometheus` for `/metrics`. The default HTTP listener is 127.0.0.1 on port 9090.

## Docker

Release images for Linux AMD64 and ARM64 are published to GitHub Container Registry. Use a fixed version for reproducible deployments. The latest stable release also gets the `latest` tag.

```sh
docker pull ghcr.io/pentaqilo/azure-sql-proxy:0.0.2
docker run --rm ghcr.io/pentaqilo/azure-sql-proxy:0.0.2 --version
```

To build from source and run locally:

```sh
docker build -t azure-sql-proxy:local .
docker run --rm azure-sql-proxy:local --version
docker run --rm -p 127.0.0.1:11433:11433 \
  -v proxy-home:/home/nonroot azure-sql-proxy:local \
  example-sql.database.windows.net --address 0.0.0.0 --port 11433
docker run --rm -v proxy-home:/home/nonroot azure-sql-proxy:local cert export > ca.pem
```

Run the export command in a second terminal after startup. This example uses SQL authentication. The non-root image contains no shell or Azure CLI. Use a logical FQDN and explicit `--remote-ip` for private endpoints in the container. For Entra use a container-compatible credential source such as managed identity and provide a protected local password file. Only expose the container to trusted networks. Container loopback is separate from the host.

## Development and releases

```sh
go vet ./...
go test -race ./...
```

The JDBC test requires JDK 21 and `JDBC_JAR` pointing to the Microsoft JDBC driver. See [GitHub Actions](.github/workflows/build.yml) for the pinned download and SHA-256 verification. Tests require no Azure credentials.

Pushes and pull requests run native tests on Linux, Windows and macOS. CI uploads checksummed binaries for Linux and macOS on AMD64 and ARM64, Windows on AMD64, and a multi-platform OCI archive for Linux AMD64 and ARM64. Pull request builds do not publish images. Release builds authenticate to GHCR using the workflow token. Pushing a version tag such as `0.0.2` or `v0.1.0` triggers a GitHub Release with GoReleaser, checksums and SBOMs after the builds succeed.

The proxy targets TDS 7.4 and TLS 1.2 with Azure SQL connection policy Proxy. Redirect, MARS, TDS 8 and Strict encryption are unsupported. See [architecture notes](ADR.md).

## License

[MIT](LICENSE)
