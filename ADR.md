# TDS session boundary

Each local connection owns a separate upstream connection. Transport routing is independent of the SQL server identity. The private endpoint IP can change without changing the logical hostname used in TLS and LOGIN7.

The [Microsoft Go driver](https://github.com/microsoft/go-mssqldb) is a client. Its internal login structures are unsuitable as a public server API. The localhost listener uses an in-memory certificate by default. Explicit plaintext mode is restricted to loopback and negotiates ENCRYPT_NOT_SUP. Upstream TLS remains mandatory. The proxy implements the initial [MS-TDS](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tds/) exchange and relays the stream after LOGINACK. It does not interpret SQL statements.

For Entra authentication the proxy validates a local password, constructs a new LOGIN7 with FEDAUTH, and removes the FEDAUTH acknowledgement from the downstream response. Azure Identity obtains tokens for new sessions. The proxy declines routing changes because a redirected host would require separate authorization and certificate validation.

The local integration test uses the [Microsoft JDBC driver](https://github.com/microsoft/mssql-jdbc) against a simulated upstream. It exercises TLS, credential replacement and a simple result set. It cannot verify Azure permissions or the complete protocol.
