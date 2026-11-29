# TLS configuration review

Scope: every TLS setting the server and the client use, on each port, and how the certificate is
handled. Method: reading the code that builds each TLS configuration, live probes of each listening
port with `openssl s_client` (read-only), and the tests of the code that changed.

## Where TLS is used

| Port | Use | Configuration | Checked |
|---|---|---|---|
| 5050 | Visitors (TLS by SNI, or plain HTTP by host) | server, min TLS 1.2 | live: 1.0 and 1.1 refused; 1.2 and 1.3 accepted |
| 5051 | Tunnel setup, reverse connections, mux, relay | server, min TLS 1.2 | live: same as 5050; plain HTTP gets no answer |
| 5052 | Admin API and panel (loopback only) | server, min TLS 1.2 | live: same as 5050; `admin.address` must be loopback |
| UDP | DTLS proxy (`proxy.address`, when enabled) | the same certificate | read, not probed live |
| 5051 (cluster) | Relay to other servers | client side, trusts `cluster.ca_file` or this server's own certificate; name checked | code |
| Passthrough | Client connects to a local service over TLS | client, verifies against the system roots or `-ca` | code, and `TestConfigAlwaysRequiresTLS12AndVerification` |
| Client to server | Tunnel client | verifies the server certificate; no option to skip it | `client/tlsconf` tests |

## Checked and correct

- **Protocol versions.** All three TCP listeners refuse TLS 1.0 and 1.1 and negotiate 1.2 or 1.3.
  Cipher suites are Go's defaults for those versions: ECDHE with AES-GCM in 1.2, the TLS 1.3 suites
  in 1.3. No weak suite is configured by hand.
- **Client verification.** The client always verifies the certificate chain and the name. There is
  no switch to turn that off.
- **Relay verification.** A server dialling a peer sets `ServerName` from the peer's address, so the
  peer's name is checked against its certificate.
- **Key file mode.** The private key is 0600, owned by the server user. The certificate, which is
  public, is 0644.
- **Self-signed fallback.** Only for a single server with no certificate files. A cluster member
  refuses to create one, so two servers cannot each end up with a different certificate.
- **Admin transport.** The admin API is served only through `tls.Listen`; there is no plain path.
- **Secure cookie.** The session cookie is `Secure`, so it is never sent over an unencrypted
  connection.

## Findings

| # | Severity | Finding | State |
|---|---|---|---|
| 1 | Medium | No warning before the certificate expires. The server did not expose its expiry, and nothing told an operator that the certificate would stop working. Clients would fail all at once. | Fixed. The expiry is exported as the gauge `lipstick_tls_certificate_expiry_timestamp_seconds`, Unix seconds. The log warns within 30 days of expiry, and logs an error once expired; it checks every 12 hours. Test: `TestCertificateNotAfterReadsTheServerCertificate`. Live: the gauge matches the certificate's `notAfter` to the second. |
| 2 | Medium (debug only) | With `debug: true`, pprof was served in plain HTTP on `:6060`, on every interface. pprof exposes the process memory, which can hold keys. | Fixed. It is bound to `127.0.0.1:6060`, and the log says it is plain HTTP. Debug is still off by default. Not probed live, since the switch was not turned on. |
| 3 | Low | The certificate is not reloaded. A renewal needs a restart. | Open, documented. The operator guide says so. A reload would need the listeners to take the certificate per handshake. |
| 4 | Low | The self-signed certificate lists only `localhost` and the loopback addresses. A client that connects by the server's real name cannot verify it. | Open, expected: the fallback is for trials. The operator guide says not to use it in production. |
| 5 | Low | The DTLS proxy uses the same certificate, but its `dtls.Config` sets no minimum version. We did not check what version the library negotiates by default. | Open. Not probed live; check the library default before rating it. |
| 6 | Info | The certificate on this host is an RSA 2048-bit key, from before the self-signed generator switched to ECDSA P-256. It is valid until 28 November 2027. | Recorded. Renewal is the operator's task. |

## What this review does not cover

- The DTLS handshake under probing; it needs a DTLS client.
- Certificate revocation (no OCSP or CRL checking). Clients trust the certificate until it expires
  or is replaced.
- Certificate transparency and key pinning for the tunnel clients.
- Behaviour when the certificate and key do not match. The loader rejects that at start, but this
  was not probed.
