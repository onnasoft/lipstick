# Public exposure review

Scope: what an unauthenticated person on the internet can reach, what each reachable port answers,
and what the server opens by default. Method: reading the listeners and the config defaults, live
probes of the public ports (read-only, against our own server), and a search of the committed files
for secrets. No code was changed in this review; the open items below need a decision first.

## What is reachable from outside

| Port | Protocol | Default | Answers an outsider with |
|---|---|---|---|
| 5050 | TCP, TLS or plain HTTP by host | open, all interfaces | Nothing for an unknown host (the connection is reset). Same for a known host while its client is offline. |
| 5051 | TLS | open, all interfaces | `GET /health` → `{"status":"ok"}` for any host. `/` → 401 `Unauthorized` for every host without the key (fixed in the tunnel-auth audit). Unknown paths and plain HTTP get no answer. |
| 5052 | TLS | loopback only | Nothing from outside. The config refuses a non-loopback address. |
| UDP (same port as 5050) | DTLS | off (`proxy.udp`) | Only when enabled. |
| Intranet ports | plain TCP and UDP | off (`intranet_ports`) | Only when enabled; bound to one interface, and only from the networks each domain allows. |

Checked live:

- Plain HTTP to 5050 for `localhost` and for `nobody-here.example.com`, on `/`, `/health` and
  `/metrics`: the same result for both, a reset connection with no bytes (curl exit 56). The
  visitor port does not tell an outsider which hosts exist.
- 5051: no `Server` header, no version string, no `/metrics`, no admin paths.
- 5052 is bound to `127.0.0.1` (checked with `ss -ltn`). We did not try to connect to it from another address.

## Checked and correct

- **Admin API on loopback.** The config refuses a non-loopback `admin.address`; the panel and its
  endpoints are not served on 5050 or 5051.
- **Metrics on loopback.** `/metrics` exists only on the admin port.
- **Intranet ports are opt-in.** Without `intranet_ports`, no plain-TCP port is opened. A wildcard
  bind (`0.0.0.0`, `::`) and a domain without `allowed_cidrs` are refused at start. A connection from
  a network the domain does not allow is closed before it reaches the tunnel.
- **DTLS is off by default.**
- **No secret files are versioned.** The keys, the configuration, the database backups and the local
  test services file are ignored; a search of the committed files found no key or password value.
- **Timeouts on the public ports.** Silent connections are dropped at the head timeout (see the
  limits in `product.md`, section 3.1).

## Findings

| # | Severity | Finding | Recommendation |
|---|---|---|---|
| 1 | Medium | No server-wide cap on open visitor connections. The limits are per IP (512) and per domain (4096), but nothing limits the total. With many domains and many addresses, the only limit is the operating system's file-descriptor limit. | Add a total cap, `limits.connections_total`, with a default. The value is a product decision: it has to fit the hardware and the expected number of domains. Not changed here. |
| 2 | Medium | The public tunnel port has no rate limit on failed setups or failed proofs (the audit's finding 3). Keys are random and at least 32 characters long, so guessing is not feasible, but a flood of attempts still costs the server CPU for each TLS handshake and each key check. | Add a per-address limit on refused setups, the same way the visitor port limits new connections. |
| 3 | Low | The reachable state of a known host with its client online was not probed. The probe used a client that was offline. | Probe it with a client online, and compare with the unknown-host answer. |
| 4 | Low | The DTLS listener, when enabled, uses the same address and port number as the TCP proxy. An operator who enables it must open the UDP port in the firewall; nothing warns about that. | Document it in the operator guide and in the startup log. |
| 5 | Info | The default `proxy.address` is `:5050`, which binds every interface. That is the intended public behaviour; a host with several addresses may want one bound. | Document how to bind one address. |

## Decisions needed from the owner

1. The total open-connection cap (finding 1): the value, and whether it is per server or per domain
   as well.
2. The rate limit on refused setups (finding 2): the threshold and the window.

Once those are decided, both are small changes with tests, the same as the earlier fixes.

## Not covered

- The configuration of the host firewall, the cloud network rules, and the router. Exposure is what the
  server opens; what the network lets through is the operator's.
- A scan of the public address from outside our network. We did not run one: it needs authorization
  from the owner of the address.
- Denial of service at scale. The findings above are by reading and by single probes, not by load.
