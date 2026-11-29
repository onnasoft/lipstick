# Security review scope

This document is the brief for an external security review and penetration test of Lipstick.
It lists what is in scope, what the server is meant to guarantee, and what is already known.
It does not run the test. The review must be done by a party outside the project team, with
written authorization from the owner of the systems tested.

## Systems in scope

Test only a server you have written authorization for, on the hostnames and addresses agreed in
that authorization.

| Surface | Default address | Who reaches it | Purpose |
|---|---|---|---|
| Proxy | `:5050` (TCP, plus UDP when DTLS is enabled) | Visitors on the internet | Routes visitors to the client's local service by TLS SNI or HTTP host. Passthrough domains are not decrypted. |
| Tunnel manager | `:5051` (TLS) | Tunnel clients | Authenticates the client with a proof keyed by its domain key, then multiplexes its sessions. |
| Admin API and panel | `127.0.0.1:5052` (TLS) | Operators, on the server host only | Accounts, domains, keys, limits, quota, clients. Refuses non-loopback addresses by configuration. |
| Health and metrics | `/health`, `/ready`, `/metrics` on the listeners above | Monitoring | No secrets; `/health` names the failing dependency. |
| Inter-server relay | Manager port of each server, TLS, authenticated with the domain key | Other servers of a cluster | Visitors that reach the wrong server are relayed to the one holding the tunnel. |
| NATS | Configured URL | Cluster servers | Presence and domain-change messages. Token authentication is supported. |
| PostgreSQL | Configured host | Servers and backup job | Domains, visitor users, request history, audit events. |

Out of scope unless agreed: the operating system of the host, the TLS certificates issued by
third parties, the local services behind the client, and the availability of a shared network.

## What the server is meant to guarantee

1. A client can only register tunnels for domains it holds the key of. A revoked or empty key is
   refused everywhere.
2. Restricted domains require a valid visitor credential on every request (HMAC authentication,
   checked per request). Whether a captured proof can be replayed is one of the things to test.
3. The admin API is reachable only from loopback, requires an account session or a bearer token,
   protects state-changing calls with a CSRF header, and records an audit event for each change.
4. Secrets (domain keys and visitor secrets) are encrypted at rest with AES-256-GCM, and the key
   file is never created by a cluster member.
5. Passthrough domains are not inspected by the server; the admin panel warns about this.
6. Slow or silent connections are closed by timeouts; a client cannot hold a visitor slot
   indefinitely; limits are enforced per IP and per domain.
7. A domain change on one server disconnects the affected clients on every server of the cluster.

## Known points to look at

These are areas where we want the reviewer's judgement, not where we want a checklist.

- Passthrough domains: the server cannot see or log HTTP requests on them, by design. The review
  should confirm the admin warning is accurate and that no request metadata leaks.
- Cluster presence: a crashed server keeps receiving visitors for up to 15 seconds. This is a
  known availability trade-off, not a confidentiality issue.
- A server cut off from NATS during a domain change keeps its clients until they reconnect.
- The DTLS proxy and the UDP path have less test coverage than TCP.
- Admin accounts use Argon2id; the console command that creates them is the only path to the
  first account. Check its handling of terminal input.
- Two-factor authentication for the admin panel is not implemented.

## Automated checks already in place

- `govulncheck` runs on every pull request, on each release tag, and weekly. It fails when a
  vulnerable function is reachable from this code. The last run reported no reachable
  vulnerabilities after the upgrades of `golang.org/x/net`, `golang.org/x/text`,
  `gorilla/websocket` and `klauspost/compress`.
- The test suite includes real PostgreSQL and NATS tests (see `product.md`, section 3.7, item 5).

## Deliverables requested from the reviewer

- A written report with each finding rated, its reproduction steps, and the affected version.
- A retest of every finding once it is fixed.
- A statement of what was not tested.
