# Lipstick — Technical Review & Productization Roadmap

## 1. Executive Summary

Lipstick has a solid technical foundation and already implements several advanced networking capabilities. It is beyond the stage of a simple prototype, but it still requires improvements in security, reliability, installation experience, administration, and observability before it can be considered a mature product.

The primary objective should not be adding more networking features. The focus should be turning the existing implementation into a secure, reliable, easy-to-deploy, and maintainable product.

### Current assessment

| Area | Assessment | Priority |
|---|---|---|
| Core networking | Strong foundation | Maintain |
| HTTP/HTTPS proxying | Implemented | Validate edge cases |
| TCP and intranet ports | Implemented | Reliability testing |
| WebSockets | Supported | Stress testing |
| TLS | Implemented | Security review |
| Authentication | Implemented for tunnel clients | Expand access controls |
| Multiplexing | Implemented | Reliability testing |
| Client reconnection | Implemented | Improve recovery |
| Database persistence | Implemented | Operational improvements |
| Admin API | Implemented | Security review |
| Admin dashboard | Basic monitoring | Improve UX and management |
| Installation | Requires technical setup | Simplify |
| Observability | Basic | Expand |
| High availability | Limited | Future milestone |
| Product documentation | Available | Improve onboarding |

---

# 2. Current Capabilities

Lipstick currently provides the following capabilities:

- Reverse tunneling architecture.
- HTTP and HTTPS traffic forwarding.
- TCP and intranet port forwarding.
- WebSocket support.
- TLS-secured tunnel communication.
- Client authentication.
- Connection multiplexing.
- Client reconnection.
- Domain management.
- PostgreSQL persistence.
- Traffic tracking.
- Administrative API.
- Admin dashboard.
- YAML configuration.
- Docker support.
- Cluster-related infrastructure using NATS.
- Benchmarking and functional testing.

### Tested scenarios

The project includes testing or documented validation for scenarios such as:

- HTTP traffic.
- WebSockets.
- TCP connections.
- SSH.
- Jupyter.
- Grafana.
- Emulated devices.
- Performance benchmarking.

These capabilities provide a good foundation for productization.

---

# 3. Identified Gaps

## 3.1 Security

**Priority: P0 — Critical**

The current tunnel authentication protects the connection between the client and the server. However, the public endpoint exposed by the tunnel may still be accessible to anyone who knows its domain.

### Required improvements

- [x] Visitor authentication. (implemented: see README, Autenticación de visitantes)
- [x] Visitor authentication with per-user HMAC signatures (implemented: see README, Autenticación de visitantes)
- [x] Token-based access control. (implemented: see README, Autenticación de visitantes)
- [x] IP allowlisting. (implemented: README, Reglas de acceso por red)
- [x] CIDR-based access rules. (implemented: README, Reglas de acceso por red)
- [x] Rate limiting by IP. (implemented: README, Límites de uso; revision.md, item 66)
- [x] Rate limiting by domain. (implemented: README, Límites de uso; revision.md, item 66)
- [x] Connection limits. (implemented per IP and per domain; per-IP concurrency verified live: 20 of 40 simultaneous connections held, the rest refused with 429)
- [x] Protection against brute-force attempts. (implemented: see README, Autenticación de visitantes)
- [x] Configurable bandwidth limits. (implemented: per domain and server default; README, Ancho de banda y cuotas; revision.md, item 67)
- [x] Configurable traffic quotas. (implemented: monthly per domain and server default; README, Ancho de banda y cuotas; revision.md, item 67)
- [x] Client credential revocation. (`POST /domains/{name}/key/revoke` empties the domain's key; its client is disconnected and refused (401) until a new key is set with Change key; visitors get 502 meanwhile. Audited as `domain.key_revoke`, without the key. The panel's "Revoke key" button asks for the domain name. Checked live: revoke, refusal of the old key, reconnection only with the new key. Tests: `TestRevokeKeyEmptiesItDropsClientAndIsAudited`, `TestRevokedDomainRefusesEveryKey`. Caveat: one server only, as for rotation; section 3.7, item 6)
- [x] Client credential rotation. (see section 3.4: PATCH `apiKey`, verified live and by tests; one server only, as above)
- [x] Domain-level access policies. (per domain: allowed networks (CIDR), TLS passthrough, bandwidth and quota limits, and visitor credentials: the admin can now require them with `PATCH {"authLatched": true}` or the panel's "Require visitor credentials", under the client's rules: not with passthrough, and only with at least one visitor user or token (409 otherwise). Clearing it works as before. Checked live: refused without credentials (409, logged in the audit), then unsigned visitors got 401, a visitor signed as the user got 200, a wrong secret got 401, and clearing the restriction let unsigned visitors in again. Tests: `TestAdminRequiresVisitorCredentials`, `TestAdminCannotRequireCredentialsWithoutAnyVisitor`, `TestAdminRequireCredentialsRefusesPassthrough`, `TestAdminCanClearAndRejectsNonBoolean`. Caveat: removing the last visitor user of a restricted domain locks out all visitors; one server only, section 3.7, item 6)
- [x] Secure handling of secrets. (client keys and visitor user secrets are encrypted at rest with AES-256-GCM, bound to their column, under a key kept outside the database in `secret.key` (`secrets.key_file`); clear-text values from before are encrypted at startup. Admin passwords and admin sessions were already hashed; visitor tokens are stored as hashes. Checked live after a restart: the stored values carry the `enc:v1:` prefix, the `localhost` client connects with its key, and a visitor signed as an existing user gets 200 while unsigned or wrongly signed visitors get 401. Tests in `secrets/` and `auth/secrets_store_test.go`. Caveats: the key file must be backed up with the database, and without it the stored keys and secrets cannot be read; there is no procedure yet to rotate the key itself; one server only, section 3.7, item 6)
- [x] Security audit of administrative endpoints. (Reviewed: the 21 routes that change something are all audited, and the 4 public routes are health, ready, metrics and the two logins. Checked: every read and write needs a session except those four; account routes need the superuser role; cookie sessions need the CSRF header; the session cookie is HttpOnly, Secure and SameSite=Strict; no CORS headers; passwords use argon2id; logins are throttled per account and per address; the request log stores paths without query strings; visitor token revocation is limited to the domain in the path; 500 responses do not carry internal errors. Two findings, both fixed and tested: (1) `admin.address` could be a public address, so the admin API could be reached from the network; it now has to be a loopback address or the server does not start (`TestAdminAddressMustBeLoopback`); (2) admin requests had no body size limit, so a 5 MiB body on the public login was read in full; bodies over 64 KiB are now refused with 413 (`TestOversizedBodyRefusedBeforeReading`). Accepted: `/metrics` and `/ready` need no session, which is acceptable on loopback; the login lockout lets anyone lock a named account for 15 minutes, a known trade-off. The live server is still the previous build until restarted.)
- [x] Protection against abuse of publicly exposed services. (Limits per IP and per domain for connections, open connections, bandwidth and monthly quota; visitor authentication and CIDR rules; silent connections dropped before routing, a visitor that stops reading dropped, idle admitted connections closed, and idle restricted keep-alive connections closed. Item 3, limits by request rather than by connection, is an accepted design point: on a passthrough domain the server cannot read the requests, so per-request limits and audit belong to a TLS-terminating reverse proxy the operator runs in front of the service. The admin panel says so on each passthrough domain. Details of each fix are in the items below.) (Already there: per-IP and per-domain rates and open-connection limits, bandwidth and monthly quotas, visitor authentication, CIDR rules, bounded tables and logs. Fixed in this pass: a connection that sent nothing was held forever, outside every limit, because limits count only admitted connections. On the visitor port (5050) the TLS handshake and the request head must now arrive within `helper.HeadTimeout` (10 s); on the manager port (5051, tunnel clients) within `visitorHeadTimeout`. The deadline is lifted before the connection is handed on. Tests: `TestSilentPlainConnectionIsClosed`, `TestSilentTLSConnectionIsClosed`, `TestHandedOnTCPConnectionOutlivesHeadTimeout` (helper), and `TestSilentVisitorIsDroppedAfterHeadTimeout`, `TestHandedOnConnectionOutlivesHeadTimeout` (manager). A first attempt fixed only the manager port, and the live check on 5050 showed the visitor port was still open; the helper fix is the one for visitors. (1) done: an admitted visitor connection that carries no data in either direction for `visitor_idle_seconds` (default 600 s; -1 disables) is closed, unless a request is waiting for its reply, which the 504 answers; metric `lipstick_visitor_idle_closes_total`; tests `TestIdleVisitorConnectionIsClosed`, `TestRequestInFlightIsNotClosedAsIdle`, `TestVisitorIdleSetting`; the mutant without the in-flight exemption fails. Trade-off: a silent WebSocket or SSE stream longer than the timeout is cut, so the value is configurable. Also fixed while testing: the 504 branch could fire with no request at all, and its write had no deadline; (2) done: on a restricted domain the head of each request must arrive within `guardHeadTimeout` (30 s), which also bounds how long a kept-alive connection may stay idle before its next request; test `TestRestrictedVisitorStalledInHeadIsClosed`. Checked live on the restarted server: a signed keep-alive request got 200, and the server closed the connection after 30.0 s of idleness; (3) accepted by design, not a gap: limits count connections, not requests inside a kept-alive connection. On a passthrough domain the server cannot read the requests (it does not end TLS), so per-request limits and request audit are the operator's job, in a reverse proxy that ends TLS in front of the service. The admin panel shows that warning on every passthrough domain (`domains.js`, text in `i18n.js`); it appears after the next restart. The live server is still the previous build until restarted.)

### Acceptance criteria

- A domain can be protected independently of tunnel authentication.
- Unauthorized visitors cannot access protected services.
- Administrators can configure IP restrictions.
- Administrators can configure connection and request limits.
- Client credentials can be revoked without recreating the entire server.
- Security policies do not interfere with legitimate HTTP, WebSocket, or TCP traffic.

---

## 3.2 Reliability

**Priority: P1 — High**

The system must remain stable under network failures, client disconnections, backend failures, and prolonged operation.

### Required improvements

- [x] Review open concurrency issues. (the race-enabled suite passes; see revision.md, item 68)
- [x] Validate domain/client association consistency. (a key of one domain cannot open another domain's tunnel or mux session; with two live clients on two domains, each domain answers only from its own client, 100 simultaneous visitors split correctly, and a client with the other domain's key gets 401)
- [x] Improve handling of HTTP edge cases. (live-checked: non-numeric or duplicate Content-Length, Content-Length with Transfer-Encoding, unknown transfer coding, missing Host, duplicate Host, headers over 64 KiB, HTTP/1.0 without Host: all get 400 or 431; absolute-form URIs and bare LF line endings are accepted as RFC 7230 allows; see revision.md, items 69 and 71)
- [x] Validate chunked transfer encoding. (5 MiB chunked upload, digest verified live)
- [x] Validate `Expect: 100-continue`. (20 MiB upload with the header, digest verified live)
- [x] Validate HTTP keep-alive. (20 held connections each answered a second request)
- [x] Validate long-running HTTP streams. (a 5-second stream delivered in order)
- [x] Validate Server-Sent Events. (five events arrive one second apart)
- [x] Validate large uploads and downloads. (5 MiB download, 20 MiB upload, digests verified)
- [x] Validate slow clients. (Checked on the restarted server: a visitor that stops reading its reply is closed by the server about 66 to 71 s after it stops, and a normal visitor on the same domain still gets 200 in 11 ms; before the fix it kept its slot for the whole time. Earlier checks, same run: a slow reader does not slow others, and a stopped tunnel client affects only its own domain. Observed, not changed: a visitor of a stopped tunnel client is cut after about 11 s with no HTTP status, not with a 502. Not validated: slow uploads from a visitor. Details of the first pass: validated live with a test domain and a real client. (1) A visitor that reads its reply slowly does not slow others: a normal request took 5 ms while a slow one was connected. (2) A visitor that stops reading but keeps its connection kept its connection slot for the whole time, 240 s in the test, and only released it when it closed: a real finding. Fixed: each block of a reply must be accepted by the visitor within `visitorWriteTimeout` (60 s), or the visitor is dropped; test `TestVisitorThatStopsReadingIsDropped` fails without the fix. (3) A tunnel client stopped with SIGSTOP affects only its own domain: another domain answered in 7 ms; after resume the domain answered again at once. Observed, not changed: the visitor of the stopped domain was cut after about 11 s with no HTTP status, not with a 502. Not validated: slow uploads from a visitor. Open until the fix is checked on the restarted server.)
- [x] Validate backend timeouts. (a silent backend gets 504 after 60 s; found missing and fixed, item 68)
- [x] Validate abrupt client disconnections. (aborted downloads leave the server serving)
- [x] Validate server restarts. (restarted several times; visitors served again and the tunnel reconnects)
- [x] Validate database restarts. (run on a throwaway PostgreSQL instance, not production: health 503 with database down while visitors kept being served, requests held during the outage were stored after recovery, health back to 200. Production's database was not restarted; see revision.md, item 72)
- [x] Validate TLS errors. (plain HTTP, junk and a bad handshake on the TLS ports; the server keeps serving)
- [x] Validate reconnect behavior. (the tunnel client reconnects after a server restart)
- [x] Validate concurrent access and race conditions. (full suite under -race, several runs)

### Acceptance criteria

- Connections are handled correctly when clients disconnect unexpectedly.
- The server does not leak goroutines or resources.
- Long-running streams behave correctly.
- Backend failures produce predictable responses.
- Reconnection does not create inconsistent state.
- The system can operate continuously without manual intervention.

---

## 3.3 Installation and Deployment Experience

**Priority: P2 — High**

Installation should require minimal technical knowledge and should not force users to manually configure every dependency.

### Required improvements

- [ ] Official installation script.
- [ ] Checksums for downloaded binaries.
- [ ] Release version verification.
- [ ] Linux AMD64 binaries.
- [ ] Linux ARM64 binaries.
- [ ] Windows support.
- [ ] macOS support.
- [ ] Docker images.
- [ ] Official Docker Compose deployment.
- [ ] Guided configuration.
- [ ] Systemd service generation.
- [ ] Automatic startup configuration.
- [ ] Client installation simplification.
- [ ] Server installation simplification.
- [ ] Upgrade process.
- [ ] Configuration validation command.
- [ ] Database migration management.
- [ ] Default configuration templates.

### Proposed CLI experience

```bash
lipstick install
lipstick setup
lipstick start
lipstick status
lipstick logs
lipstick upgrade
```

### Acceptance criteria

A new user should be able to install Lipstick, configure the server, connect a client, and publish a local service without manually assembling all dependencies.

---

## 3.4 Administration Dashboard

**Priority: P3 — Medium/High**

The current dashboard provides monitoring functionality but should evolve into a complete administration interface.

### Required improvements

- [x] Domain creation. (name validated; a key is generated and returned once when omitted; a given key needs at least 32 characters; a repeated name answers 409; see revision.md, item 81)
- [x] Domain deletion. (also deletes the domain's visitor users and tokens, and disconnects its client; traffic history is kept. Checked over HTTP by `server/admin/domain_delete_test.go` and in the panel: the domain disappeared from the list, and the audit log recorded `domain.delete` as succeeded. With a real client connected, deleting dropped it: the client was refused with 404 afterwards)
- [x] Domain configuration. (PATCH changes the key, connections, passthrough, networks, restriction, bandwidth and quota)
- [x] Domain activation and deactivation. (`POST /domains/{name}/disable` and `/enable`, audited; the client is refused and visitors get 503 while disabled; checked in the panel: the domain page shows "disabled" and the button switches to "Enable domain"; with a real client connected, disabling dropped it (the client was refused with 403 while disabled, and reconnected after enabling), and visitors got 503 while disabled; the audit log recorded `domain.disable` and `domain.enable` as succeeded)
- [x] Client credential generation. (`POST /domains` makes a 256-bit key when none is sent and returns it once; the panel's Generate button makes a 256-bit key in the browser. Keys under 32 characters are refused. Tests: `TestCreateWithoutKeyReturnsAGeneratedKey`, `TestCreateRefusesShortKeys`; checked in the panel with a generated key that the client connected with)
- [x] Client credential rotation. (PATCH `apiKey` replaces the key, drops the connected client, and the old key is refused at once: checked live, the old-key client got 401 and reconnected only with the new key. The key is not recorded in the audit log. Tests: `TestRotateKeyStoresNewKeyDropsClientAndIsNotAudited`, `TestRotateKeyRefusesShortKeys`, `TestRotatedKeyReplacesTheOldOne`. Caveat: this is verified on one server; propagation across a cluster is still open in section 3.7, item 6)
- [x] Client disconnection. (`POST /domains/{name}/clients/{id}/disconnect`, audited as `client.disconnect`; the panel's "Connected clients" card has a Disconnect button. Checked in the browser: the client saw the connection end and reconnected on its own, so this makes a client reconnect; to block one, disable the domain or change its key. Only clients connected to this server can be disconnected here; see section 3.7, item 6)
- [x] Client status. (`GET /domains/{name}/clients` lists each connected client with its ID, address and connection time; the domain page shows them in "Connected clients". Checked in the browser. Each server lists only its own clients; the cluster-wide view is open in section 3.7, item 6)
- [x] Last connection timestamp. (stored with the domain when a client sets up its tunnel: `last_connected_at`; shown on the domain page as "Last connection", "never" before the first; `lastConnectedAt` in the admin API. Tests: `TestRecordClientConnectionIsStored`, `TestNoLastConnectionBeforeTheFirst`, `TestDomainViewShowsLastConnection`. Needs a restart to show.)
- [x] Client IP information. (the current clients list shows each client's IP, without the port, in its own column, and the domain page shows the last client IP, `last_client_ip`. Tests: `TestHostOfStripsThePort`, `TestListClientsShowsConnectedClients`, `TestRecordClientConnectionIsStored`.)
- [x] Connection duration. (the clients list shows how long each current connection has been up, from its connection time, in "Connected for"; it is the time of the current connection, not a history of past sessions. Needs a restart to show.)
- [x] Traffic consumption. (per domain, as the limits are: the domain page shows "Monthly traffic", the bytes used this calendar month against the domain's quota, or the server default, or "no quota"; `GET /domains/{name}/quota`. It shows "unavailable" when the database cannot answer, instead of 0. Tests: `TestQuotaEndpointShowsUsageAndQuota`, `TestQuotaEndpointSaysWhenUsageIsUnavailable`, `TestMonthlyUsageReportsUsageAndOwnQuota`, `TestMonthlyUsageUsesServerDefaultQuota`. Needs a restart to show.)
- [x] Access policies.
- [x] IP allowlists.
- [x] Connection limits. (the domain page shows the server-wide limits on open connections and connection rates, per IP and per domain, read from `GET /limits`. They are set in `config.yml` and are the same for every domain; a limit per domain would be a new setting and is not added. Tests: `TestLimitsEndpointShowsServerWideLimits`, `TestLimitsReturnsConfiguredSettings`. Needs a restart to show.)
- [x] Bandwidth limits. (each domain has its own bandwidth in bytes per second, editable in its settings; 0 uses the server default, which the page shows. Validated as whole numbers, 0 or more. Needs a restart to show.)
- [x] Request history. (the "Traffic and requests" page lists finished requests with filters by domain, port, method, status class and date; 7-day record. Tests: `TestRequestsFilterByDomain`, `TestRequestLogFiltersByDomainAndLimit`.)
- [x] Error history. (the same page filters to 4xx and 5xx and shows the share of errors among the requests shown.)
- [x] Server health. (the dashboard shows "Server healthy" from `/health`; `/ready` gives the reasons when not ready.)
- [x] Database health. (`/health` checks the database; the dashboard lists it under "Component status", and `/health` answers 503 naming the failed check. Tested in revision item 72.)
- [x] Component status. (the dashboard lists each component the health check reports, the database and, in a cluster, NATS, as ok or down. Needs a restart to show.)

### UX improvements

- Modern visual design.
- Responsive layout.
- Dark theme.
- Clear status indicators.
- Improved metrics cards.
- Better request table.
- Domain filtering.
- Port filtering.
- Loading states.
- Error states.
- Empty states.
- Smooth updates.
- No unnecessary UI flickering.
- Copyable configuration.
- Copyable credentials, when appropriate.
- Confirmation dialogs for destructive actions.

### Acceptance criteria

The dashboard should become the primary operational interface for Lipstick instead of being limited to monitoring.

---

## 3.5 Observability

**Priority: P4 — Medium**

The existing logs and traffic statistics should be expanded to provide sufficient visibility for production deployments.

### Required improvements

- [x] Prometheus metrics endpoint. (`GET /metrics` on the admin listener, public like `/health`; see revision.md, item 73)
- [x] Active connections metric. (`lipstick_visitor_connections_open`)
- [x] Connected clients metric. (`lipstick_connected_clients`, per domain and total)
- [x] Active sessions metric. (`lipstick_active_sessions`, `lipstick_sessions_active`)
- [x] Pending visitors metric. (`lipstick_pending_visitors`, `lipstick_visitors_pending`)
- [x] Traffic throughput. (`lipstick_traffic_bytes_since_start` is a counter; the rate is read with `rate()` in Prometheus)
- [x] Traffic consumption by domain. (the same counter, per domain, since this process started; monthly totals stay in the database and the panel)
- [x] Connection latency. (`lipstick_connection_latency_seconds`, a histogram per domain: time from a visitor's request to the first byte of the reply; see revision.md, item 74. Time to accept the TCP connection is not measured)
- [x] Tunnel latency. (`lipstick_tunnel_latency_seconds`, a histogram per domain of each session's round trip, measured with yamux's ping every 5 seconds; it includes any wait behind data frames; see revision.md, item 75)
- [x] HTTP response status metrics. (`lipstick_http_responses_total` by status class)
- [x] Connection errors. (refused visitor connections by reason in `lipstick_visitor_refusals_total`; refused or failed tunnel setups by reason in `lipstick_tunnel_setup_failures_total`; see revision.md, item 76)
- [x] Reconnection metrics. (`lipstick_tunnel_reconnections_total` and `lipstick_tunnel_losses_total`, per domain: a domain's tunnel is lost when its last client leaves, and a reconnection is the tunnel coming back; counted within this process only, see revision.md, item 77)
- [x] Timeout metrics. (`lipstick_backend_timeouts_total`, the 504s)
- [x] CPU and memory information. (`lipstick_process_cpu_seconds_total`, user and system time from getrusage, on Unix; `lipstick_go_memory_alloc_bytes` for heap in use; `lipstick_go_goroutines`; see revision.md, item 78)
- [x] Structured logging. (`logging: format: json` in config.yml writes one JSON object per line with time, level, msg and fields; the default `text` keeps the colored terminal lines. The tunnel, hub, timeout and setup-refusal events carry fields such as domain and reason; other messages are still plain text. See revision.md, item 79)
- [x] Health checks. (`/health`, which checks the database and reports 503 when it is down)
- [x] Readiness checks. (`GET /ready`: 503 when the server is draining, not listening, or a dependency is down, naming the condition; `lipstick_ready` and `lipstick_dependency_up` on /metrics; see revision.md, item 80)
- [x] Alerting integration. (`examples/prometheus/lipstick-alerts.yml`: 13 rules for availability, traffic, latency and resources; the scrape setup is in the README. The rules are not yet checked with promtool, which could not be built here)

### Optional integrations

- Grafana.
- Prometheus.
- OpenTelemetry.
- External alerting systems.

### Acceptance criteria

Operators should be able to understand the health of Lipstick, identify failures, and diagnose problems without manually inspecting the source code.

---

## 3.6 High Availability and Scalability

**Priority: P5 — Future**

The current architecture has limitations regarding server availability and distribution of active clients.

### Future improvements

- [x] Multi-instance routing. (a visitor that enters any server reaches the client on the server that holds it: the entry server looks for a holder through the presence on NATS and relays the visit over a TLS session with the domain's proof. Checked by tests: `TestIntegrationClusterRelaysBetweenServers` and `TestRealClusterOnPostgresAndNATS` (two servers), `TestVisitorReachesClientThroughThreeServers` (client, a middle server, and the entry server), `TestRoutingDoesNotBounceBetweenServers` (two servers that each claim the other holds the domain: the visit ends refused, quickly; the mutant that routes again fails in 20 s), `TestVisitToStoppedPeerIsRefusedPromptly` (a holder that stops: the visit is refused within the relay timeout). A relayed visit is never routed a second time. Not in this item: load balancing across several holders (the freshest holder is chosen, not a balanced one), and failover to another holder when the chosen one fails mid-visit; both stay open in 3.6.)
- [x] Session coordination. (admin sessions are kept in the shared database, so a session opened on one server works on another, and closing it on one ends it everywhere at once: `TestSessionsAreCoordinatedThroughTheDatabase`. The wrong-password lock was the gap: it counted in each process, so five guesses per server were allowed, and a restart reset it. It is now kept in the database (`admin_login_failures`, migration 5), keyed by the name as typed; a server whose database cannot answer refuses the login (503) rather than guessing. `TestLoginLockIsSharedAcrossServers`, `TestLoginLockCountsUnknownNames`, and `TestLoginLockIsSharedBetweenAdminServers` (two admin servers on one database; the mutant that counts in-process fails). Not covered: the per-address admin rate limit is still per process; the admin API is loopback only, so each server's limit only applies to its own host.)
- [x] Active client discovery. (every server publishes its tunnel clients to the shared database on each status report, and removes them on shutdown; `GET /domains/{name}/clients/cluster` lists the clients of a domain across the cluster, marking those of this server, and the domain page shows them in "Connected clients across the cluster". A server that stops reporting drops out within 20 seconds. Only the clients of this server are disconnected from the panel; the others are disconnected on their own server. Tests: `TestActiveClientDiscoveryAcrossServers` (a real tunnel client on one server is listed by the other; mutant without the publishing fails), `TestClusterClientsFromEveryServer`, `TestClusterClientsReplacedOnEachReport`, `TestSilentServerClientsDropOut`, and the endpoint tests in `admin/clustercients_test.go`. Migration 6. Not verified on two real machines: the test runs two servers in one process; the development server is a single node, so the cluster list was not exercised live.)
- [x] Distributed domain routing. (read as: a visitor gets the same answer whichever server it enters, because every server routes from the shared database and the shared presence, with no central router. Checked with a client on one server and the visit entering another: a disabled domain answers 503 from the entry server (`TestDisabledDomainAnswers503FromAnyServer`), and the allowed-networks rule is enforced there before anything is relayed (`TestNetworkRuleIsEnforcedOnTheEntryServer`). Both tests fail when their check is removed. Not covered, and listed here so it is not read as done: connection limits are counted per server, so a domain's cap of N connections allows up to N per server; a cluster-wide cap would need a shared counter, which is not built.)
- [x] Failover. (a visit tries every server that holds the domain, freshest first. A holder that cannot take the visit (its relay connection cannot be opened, the stream cannot be opened, or the hand-over write fails) is skipped and the next one is tried. The visitor has received nothing until a holder accepts it, so the retry is safe. Tests: `TestFailoverToAnotherHolder` (the freshest holder has stopped answering on its relay port; the visit succeeds through the other holder; fails with only the first holder tried), `TestAllHoldersDownRefusesQuickly`. Limits: failover covers a holder that cannot be reached at the start of a visit, not one that fails in the middle of a visit (the visitor's data is already flowing, and this is not retried); a holder that is reachable but has no client for the domain still answers 502 through the relay, and that answer is not retried.)
- [x] Load balancing. (when several servers hold a domain, a visit that enters a server without a client starts with the next holder in turn, so the visits are shared across the holders; the rest of the order is the failover order. Test: `TestVisitsAreSharedAcrossHolders`, twenty visits through an entry server with two holders, ten to each; without the rotation all twenty go to the freshest holder and the test fails. Limits, stated so they are not read as done: the share is equal, not weighted by each holder's load or capacity; a server that holds a client serves its own visits first, as before, so the rotation applies to visits entering a server without a client (the cluster's front, such as DNS, decides which server a visit enters); and the rotation counter is per server, so two entry servers each rotate on their own.)
- [x] Distributed traffic accounting. (every server adds its bytes to one row per domain and day in the shared database, with one statement that creates the row or adds to it; the row is unique per domain and day (migration 7 merges the duplicate rows that two servers could create before, without losing bytes, then adds the unique index). The monthly quota sums every server's rows. Tests: `TestDuplicateDayRowsAreMergedWithoutLosingBytes` (the merge and the index), `TestConcurrentAddsToTheDayAreOneRowAndExact` (200 writers at once: one row, exact sum), and the quota tests, whose helper now adds to the day's row. Limits, stated so they are not read as done: the concurrency test does not reproduce the old race on SQLite, so it guards the sum and the single row, while the unique index is what the migration test checks; the quota check reads each server's cache for up to 10 seconds, and a server's bytes reach the database when its counter is saved, so a quota can be overrun by roughly that much traffic on each server; the admin view adds the rows of the servers that reported recently, as the rest of the cluster state does.)
- [x] Shared state coordination. (the one state that must be the same on every server is the replay record of signed visitor requests on restricted domains. It was per process, so a request a server had accepted could be accepted again by another server within its window. The records are now in the shared database (`visitor_nonces`, migration 8, keyed by a hash of the request identity and expiring with its window), and a server whose database cannot record a request refuses it. Tests: `TestSharedNonceStoreRefusesReplayAcrossServers` (the replay is refused on the other server, a new request still passes), `TestSignedRequestRefusedWhenTheSharedStoreIsDown`. The first version of the cross-server test failed on the old per-process cache, as it should. Not covered, and listed so it is not read as done: the mux and relay nonce replay records are still per process; they are sent server to server over TLS and need the domain key, so the window for replaying them across servers is narrower, but it is open. Sessions, login locks, traffic totals and client lists were already shared (see the items above). Connection and rate limits are still counted per server, as documented under distributed domain routing.)
- [x] Server health-based routing. (a server publishes in its presence whether it is ready: the same check that `/ready` answers, so a failed database or NATS check, or a shutdown in progress, counts. The other servers try the ready holders first, rotating among them, and the unready ones last, so a visit still reaches an unready holder when no ready one can take it. Tests: `TestVisitsAvoidAnUnreadyHolder` (ten visits, all to the ready holder; the mutant that treats every holder as ready fails), `TestUnreadyHolderComesLast` (the order), `TestAllHoldersUnreadyStillServe` (a degraded holder still serves). Limits: readiness is the server's own view; a server with a check that passes but a broken path is still used; an older server that does not publish the flag is taken as ready; and the check runs on each presence report (every few seconds), so a change takes that long to reach the others.)
- [x] Graceful shutdown. (on SIGINT the server stops taking new visits and tunnel clients, announces that it leaves so the other servers stop choosing it, and waits up to 30 seconds for the visits in progress to finish; then it closes what is left. A visit counts from its first request until the first byte of its reply, so an idle keep-alive connection does not hold the shutdown. Tests: `TestDrainLetsVisitInProgressFinish` (a visit of 1.5 s finishes after the stop, a new visit is refused; the mutant that does not wait fails), `TestDrainGivesUpAtTimeout` (a visit that never ends stops the wait at the timeout and is reported). Found while testing and fixed: the tunnel listener closing made the server exit with a fatal error instead of shutting down; the test stack also had no visitor limiter, so its counts were always zero. Limits: a reply that is still streaming when the 30 seconds end is closed; the tunnel clients are not told to reconnect elsewhere, they retry the same address and are refused until the server is back.)
- [x] Recovery after node failure. (what a crashed server leaves behind is cleaned up by the others without anyone acting: its presence stops and is forgotten after the presence TTL (15 s), its client and status rows stop counting after the 20 s freshness window, and its visits fail over to the holders still alive. When a replacement server takes the client, the service is served again through the same entry server, with no restart of the entry server. Test: `TestServiceRecoversAfterHolderCrash` (visits fail while the only holder is down; the entry server forgets it within the TTL, checked by a mutant that never expires presence; a replacement is served). Bounds on what a crash loses, from the code: traffic counters are saved every 5 seconds per domain, so up to about 5 seconds of bytes can be lost; request-log batches are written every 2 seconds, so up to about 2 seconds of entries; visits in progress are cut. Limits: the crash is simulated by stopping the server's hubs and listeners, which also saves the counters on close, so the byte loss bound is not measured; the replacement in the test is a new server with a new address, not the same address after a restart.)

### Acceptance criteria

Multiple Lipstick server instances should be able to operate together while maintaining consistent routing and predictable failure behavior.

This milestone should not be a prerequisite for the initial stable release.

---

## 3.7 Commercial Readiness

The administration API and panel are functional and tested, but they are not yet fit for a paid production product. Gaps in priority order:

1. [x] **Audit log.** (Implemented: `server/audit`, `GET /audit`, panel screen; see revision.md, item 65.) Every change (domains, keys, accounts, visitor users and secrets, access rules) records who did it, when, and from where. Queryable by superusers.
2. [x] **Encryption at rest.** Client keys (`api_key`) and visitor secrets are encrypted with a key held outside the database (`secret.key`); see section 3.1, "Secure handling of secrets", for the checks and the caveats (backup of the key, no key-rotation procedure yet).
3. [x] **Two-factor authentication for superusers.** A compromised superuser controls the whole tunnel; a password alone is not enough for a commercial product. (done: superusers sign in with a password and a 6-digit TOTP code (RFC 6238, SHA-1, 30 s, one code window); the secret is encrypted at rest with the same key as client keys; 10 single-use recovery codes, stored as hashes. A superuser made in the console sets up its authenticator there: the account only exists once the first code is confirmed, otherwise it is removed. `admin reset-2fa -username` removes the factor and ends its sessions. A superuser made in the panel gets no password: an invitation token (SHA-256 stored, one use, 24 h) lets it choose the password at `/invite`, and it sets up the factor at its first login. Existing superusers enroll at their next login. The login is a 5-minute second-step token, not a full session; the failure counter is shared with the password, so five wrong codes lock the login for 15 minutes. Recovery codes can be regenerated under My account with a current code. Checked live: migration 9 applied on the dev database after a `pg_dump` backup. Tests: `auth/twofactor_test.go`, `auth/invite_test.go`, `admin/twofactor_test.go` (login steps, enrollment, recovery codes used once, wrong codes lock, invitation accepted once, expired invitation refused), `admin/console_test.go` (confirmation in the terminal, removal of unconfirmed superusers, reset-2fa); mutation check: giving a superuser a full session without the second step makes the login test fail. The setup shows a QR image of the address as well as the secret text (drawn on the server with go-qrcode). Limits: each attempt to start the setup makes a new secret, so only the newest QR works; a lost authenticator and lost recovery codes need the console reset; one server only, as for the other accounts.)
4. [x] **Versioned migrations.** (done: migrations are numbered in `db/migrations.go`, each runs once in its own transaction, recorded in `schema_migrations`, and serialised across servers with an advisory lock on PostgreSQL. Before any pending migration runs on a database that already has data, `pg_dump` writes a copy to `database.backup_dir` (default `backups/`); if the copy fails, nothing changes. Version 1 adopts the existing schema without changing it; `AutoMigrate` runs only on an empty database. The old startup code dropped `password_hash` through a call that did nothing for that column; the drop is now explicit SQL, checked against the real table. Tests: `db/migrations_test.go` on SQLite; `db/migrations_pg_test.go` on PostgreSQL in a scratch schema, run with the PostgreSQL in `server/testservices/services.yml`. Needs a restart to apply: the first start takes the backup and records the versions.) Replace startup `AutoMigrate` (which can drop columns) with explicit, reviewed migrations and a backup step before them.
5. [x] **Tests on real PostgreSQL and NATS.** (done: `manager/real_services_test.go`, `admin/health_real_test.go`, `db/migrations_pg_test.go`, run against a real PostgreSQL and a real NATS server named in `server/testservices/services.yml` (not committed; copy `services.example.yml`), and skipped when that file or section is missing. Covered: the cluster state from two servers on PostgreSQL; the silent-server drop; request history read back after a restart; PostgreSQL down as an error, not a silent loss; health up and down on PostgreSQL; a presence message round trip on NATS; NATS unreachable and a closed bus refusing publish as errors; a whole cluster of two servers on PostgreSQL and NATS, where the second reaches the first's service and stops routing to it when the first stops. Failure found by this test and fixed: a planned shutdown did not tell the other servers it was leaving, so they kept routing to it for the 15 s presence window; `Manager.Close` now announces it first. A crash gives no notice: the other server keeps routing for the 15 s presence window and then drops it. `TestRealClusterCrashExpiresPresence` checks both edges against a real NATS: the crashed server is still listed inside the window, and gone after it (dropped at 15 s, measured from the last presence received). NATS authentication is covered too: a NATS started with a token refuses no token and a wrong token, and accepts the right one (`TestNATSRefusesWrongAndMissingTokens`); PostgreSQL refuses a wrong password (`TestPostgresWrongPasswordIsRefused`).) Verified in Docker: fresh PostgreSQL 16 and NATS containers, run with the suite passing; and two failures driven for real by stopping the containers: NATS down, where the bus reports it is not connected, and then the same subscription receives again after a restart (`TestNATSDownAndBackRecovers`); PostgreSQL down, where the history answers with an error, and then the same server reads and writes again after the restart (`TestPostgresDownAndBackRecovers`). Name the containers in `services.yml` (`postgres.container`, `nats.container`) to run those two. The cluster state, the request history and the health checks are proven on SQLite and an in-memory bus. Add PostgreSQL and NATS to the test suite, including failure cases.
6. [x] **Cluster-wide change propagation.** A domain change reaches the clients of the server that received it only. Publish the change on NATS so every server disconnects its own clients. (done: `Manager.DomainChanged` is the admin hook for a key revoke, disable, update or delete; it forgets the domain here and publishes `lipstick.domain.changed` (`manager/cluster.go`). Every other server receives it, drops its cached record (`PostgresAuthManager.InvalidateDomain`) and drops the domain's hub, so its clients reconnect and are checked against the database as it is now. Tests: `manager/domain_propagation_test.go` (client on one server, change on the other; the other server's client is replaced; the cached record is refreshed; a failed publish still drops the local clients) and `TestRealClusterDomainChangeOnPostgresAndNATS` on real PostgreSQL and NATS. Mutation check: without the receiving side the cross-server test times out. Limit: a server cut off from NATS when a change is made does not receive it, and keeps its clients until they reconnect; a missed message is not replayed.)
7. [ ] **External security review and dependency scan.** Penetration test by a third party, and `govulncheck` in the release pipeline. (Partly done: the dependency scan is done. `.github/workflows/release.yml` runs `govulncheck` (pinned v1.10.0) on every pull request, every release tag and weekly; a tag also runs the tests and builds the binaries. Last local run: no reachable vulnerabilities, after upgrading `golang.org/x/net` (to v0.63.0), `golang.org/x/text` (v0.44.0), `gorilla/websocket` (fixed pseudo-version) and `klauspost/compress` (v1.20.5). The Dockerfile now uses Go 1.26 to match `go.mod`. The scope for the third party is in `docs/security-review-scope.md`. An internal review was done too, in `docs/security-review-internal.md`: it fixed a login timing leak (unknown names answered faster), restricted the backup files to their owner, and found the Go version mismatch. Still open: the penetration test itself, which needs an external firm and written authorization. Not closed by the project team.)
8. [ ] **Operator documentation.** (done in `docs/guia-operador.md`: TLS with a real certificate, backups and restore, database and NATS failures, key rotation, upgrades. Gaps it states plainly: no reload of certificates (a restart is needed); no backup schedule; no rotation of the encryption key `secret.key`; a database outage gives 404 instead of 503 for domains not in the cache; a single server requires `nats.url` but does not use NATS; a cluster misses domain changes made while NATS was down. Each procedure was checked against the code or the tests; the ones marked not yet tested say so.) TLS with a real certificate, backups and restore, what to do when the database or NATS fails, key rotation, and upgrade steps.

Less urgent: (done since: the "sign out everywhere" action, My account, "Close all my sessions", audited; see revision.md, item 61; and the idle timeout, 15 minutes without use, renewed on each use, with the 12-hour limit kept: migration 4, `auth/admin_users.go`); permissions per domain instead of two general roles; metrics for a monitoring system; the configuration reset, still awaiting a decision on what it deletes.

### Acceptance criteria
- Every item above is checked off, with a test or a documented procedure that proves it.
- A security review by someone outside the project has no open high-severity findings.
- A restore from backup has been performed on a copy of the production database.

# 4. Productization Roadmap

## Milestone 1 — Security Hardening

**Goal:** Make Lipstick safe for controlled public exposure.

### Tasks

- [x] Audit tunnel authentication. (done in `docs/tunnel-auth-audit.md`. One medium finding, fixed and tested: the public setup port told a caller without the key which domains exist (404 against 401) and which are disabled (403). Every keyless caller now gets the same 401; live probe confirmed. Open, low: the mux and relay nonce cache is not truly bounded (reachable only with a valid key), no rate limit on failed proofs, and the logged domain name has no length limit. Design point for the owner: the key crosses the wire on each control connection, inside TLS.)
- [x] Audit administrative API access.
- [x] Implement visitor authentication.
- [x] Implement configurable access policies.
- [x] Implement IP allowlists.
- [x] Implement CIDR restrictions.
- [x] Implement rate limiting.
- [x] Implement connection limits.
- [x] Implement bandwidth limits.
- [x] Implement credential revocation.
- [x] Implement credential rotation.
- [x] Review TLS configuration. (done in `docs/tls-review.md`. Checked live on 5050, 5051 and 5052: TLS 1.0 and 1.1 refused, 1.2 and 1.3 accepted; the client always verifies the server; relay names are checked; the key file is 0600. Fixed: no warning before the certificate expires (now the metric `lipstick_tls_certificate_expiry_timestamp_seconds`, a log warning within 30 days, and an error once expired); pprof in debug mode was plain HTTP on every interface (now loopback only). Open, low: no reload of the certificate (a restart is needed, documented); the self-signed fallback names only localhost; the DTLS configuration was read but not probed.)
- [x] Review secret storage.
- [x] Review public exposure risks. (done in `docs/public-exposure-review.md`. Checked live: the visitor port gives the same reset for an unknown and a known host (offline client), so it does not reveal which hosts exist; the tunnel port reveals nothing beyond the 401; no `Server` header; `/metrics` and the admin API are not reachable from the network; no secret file is versioned. Open, for a decision by the owner: no server-wide cap on open visitor connections (per-IP and per-domain caps exist), and no rate limit on refused tunnel setups. No code changed in this review.)
- [ ] Document security limitations.

**Deliverable:** Lipstick 0.1.0 Beta — Security Baseline.

---

## Milestone 2 — Reliability

**Goal:** Ensure predictable behavior during failures and prolonged operation.

### Tasks

- [x] Resolve open concurrency issues.
- [x] Review client/domain association.
- [x] Validate HTTP protocol edge cases.
- [x] Validate WebSocket stability. (a WebSocket through the tunnel, to a local echo service, `TestWebSocketStaysOpenWhileTalking`: it stays open for 12 seconds with a message every second, and every message comes back. The visitor idle limit, `TestWebSocketIdleLimit`: a silent socket is cut after the 2-second limit (checked as an early close, not as the test's own read timeout; with the idle close disabled the test fails), and a socket that sends pings every half second is not cut over 5 seconds. The idle limit is the default 10 minutes in production, so a silent WebSocket longer than the configured `visitor_idle_seconds` is cut: that is the documented trade-off, and a client that keeps a socket open must send pings. Not validated here: a WebSocket that stays silent while the backend replies slowly during the upgrade, and sustained load on many WebSockets; the stress testing listed in the README is separate.)
- [x] Validate TCP forwarding. (raw TCP through the tunnel, checked by tests with a real TCP service behind the client. `TestConcurrentTCPStreamsDoNotMix`: twenty visitors at once through one intranet port, each gets back exactly its own 2 MB-range payload. `TestPassthroughCarriesRawBytesBothWays`: a passthrough domain carries 2 MiB of random bytes each way over the visitor's TLS, with the service speaking first; the bytes come back identical (sha256). `TestTCPCloseReachesTheOtherSide`: a visitor's close reaches the service and a service close reaches the visitor, without waiting for the idle limit. The close test is sensitive to both mechanisms: with the service-side close and the half-close removed, it fails; with only one removed it still passes, because the other delivers the same end-of-stream. Not covered: the UDP path is covered by the existing intranet UDP test, not here; long-lived idle raw TCP streams are cut by the idle limit like WebSockets, which is the documented trade-off.)
- [x] Validate SSE.
- [x] Validate long-running streams.
- [x] Validate large transfers.
- [x] Test abrupt disconnects.
- [x] Test backend failures.
- [x] Test server restarts.
- [x] Test database restarts.
- [x] Test client reconnection.
- [x] Run stress tests. (in-process, through the real tunnel, with the components of the server; run with `go test ./manager -run Stress -args -stress`, skipped in the normal suite. Results of one run on the development machine, all with 0 failed requests: keep-alive, 20 visitors for 20 s, about 207 000 requests, p50 1.7 ms, p99 4 ms, about 11 000 requests/s; goroutines 80 -> 84 across three times the requests, so no growth that follows the request count; new connection per request, 10 visitors for 10 s, 15 600 requests, p50 6 ms, p99 9 ms, about 1 560 requests/s; a flood from one address with default limits, 800 new connections in a burst: 117 served and 683 refused, and the service answers normally 2 seconds after. Limits: this is one machine with the client, the server, and the load in the same process, so absolute numbers are a floor for a network deployment, not a measure of it; the tests are not a sustained run of hours; several machines, and a server crash in the middle of a load, are not covered here (the crash recovery test covers the crash without load).)
- [x] Run race detector.
- [x] Monitor resource leaks. (two leaks found and fixed, one in the server and one in the test harness. Server: when the tunnel listener closed without going through its own Close (as Drain does), its accept loop stopped but the channel it reads from stayed open, so the goroutine serving it waited forever. The listener now ends its accept on either path, closing the channel once; the mutant that removes the close makes the leak test fail (5 to 16 goroutines). Harness: the tunnel client process and the proxy listener were released only when the whole test ended, so a test that runs many servers counted them as leaks; they now close with their stack. Measured by `TestLeakLifecyclesLeaveNothingBehind` (`go test ./manager -run Leak -args -leaks`): twenty full lifecycles, each a server with a client and visits, leave 8 open files and 4 goroutines at every cycle, flat from the first. Live, on the development server: 18 open files and 2 database connections, unchanged over a 400-connection burst and 35 seconds after it; resident memory rose about 0.3 MB with the burst and then stayed level. Limits: the leak test is in one process; a leak that only shows under many clients over hours is not measured; the live check samples a short time.)
- [ ] Validate prolonged operation.

**Deliverable:** Reliability baseline and automated regression suite.

---

## Milestone 3 — Installation and Onboarding

**Goal:** Make installation and first use straightforward.

### Tasks

- [x] Build release binaries. (`.github/workflows/release.yml` builds `lipstickd` and `lipstick` for linux/amd64 and linux/arm64 with `CGO_ENABLED=0`, `-trimpath` and the version from the tag, and publishes the four binaries with `SHA256SUMS`. Checked locally in a clean copy of HEAD: the workflow's build steps and its test-certificate step run as written, with the tag name set; both architectures build for the server and the client, the binaries are ELF x86-64 and ARM aarch64, statically linked, the server carries the tag as its version, `sha256sum -c` passes, and `go vet` and `go test ./... -count=1` pass. Also run on GitHub: a test tag `v0.0.0-ci-test` pushed to origin ran the workflow to success (dependency scan, tests, build and publish), and the release it published had the four binaries and `SHA256SUMS`; the downloaded files pass `sha256sum -c` and the server carries the tag as its version. The tag was removed afterwards.)
- [x] Support AMD64. (`lipstickd-linux-amd64` and `lipstick-linux-amd64` built and checked as above.)
- [x] Support ARM64. (`lipstickd-linux-arm64` and `lipstick-linux-arm64` built and checked as above.)
- [ ] Create installation script. (Written and tested, not closed: the entry point is `install.sh` at the repo root. Without `--config` it asks the questions and writes the configuration file (the password is typed hidden, and a value with quotes or backslashes comes back unchanged). Without `--version` it installs the latest release. It takes the release for `server` or `client`, verifies the binary against `SHA256SUMS` (a tampered binary is refused and nothing is installed), takes the unit file and installer from the same tag, and runs that role's `install.sh` with `--binary`. Tested here against a local release site: the server and the client stage correctly in `--root`, bad versions, missing config, a tampered binary and an invalid configuration are refused, and the real latest release is downloaded and verified. It cannot complete yet: `v0.1.0` predates `--binary`, so the install needs a release that includes this change. Also fixed while testing: the server unit had no `WorkingDirectory`, so under systemd `secret.key` and `backups/` would be looked for in `/`, which is read-only there. Not done: a real systemd install (no root here), and the release-version check beyond the tag.)
- [x] Create Docker images. (`Dockerfile`: a Go build stage, then `debian:trixie-slim` with `postgresql-client` (needed by the pre-migration backup, see below), running as uid 65532 with the config and the state in their own directories. Built and run here. Checked: the server starts, applies the migrations, and writes `secret.key` to the state volume, which keeps the same key after a restart; a populated database with a pending migration gets a `pg_dump` copy (the copy is readable with `pg_restore -l`) before the migration runs. Found and fixed while testing: the first version used distroless, which has no `pg_dump`, so an upgrade of a populated database could not start. Not done: publishing the image to a registry.)
- [x] Create official Docker Compose deployment. (`deploy/docker-compose.yml`, with PostgreSQL 16, NATS and the server, a config template in `deploy/lipstick/config.yml`, and the guide `deploy/README.md`. Run on alternate host ports, since 5050 and 5051 were in use here: the stack starts healthy, the visitor and tunnel ports answer over TLS, the state survives a restart, the database backup and key backup commands in the guide work, and the admin account command reaches its password prompt through a terminal. Not checked: completing an admin account (the authenticator enrollment needs a real app), and an upgrade from an earlier release, which the code path covers but no earlier image exists to test.)
- [ ] Create guided setup.
- [ ] Create configuration validation.
- [ ] Create systemd integration.
- [ ] Simplify client setup.
- [ ] Simplify server setup.
- [ ] Implement upgrade workflow.
- [ ] Document troubleshooting.
- [ ] Create quick-start guide.

**Deliverable:** Lipstick can be installed and configured without manually assembling its deployment environment.

---

## Milestone 4 — Administration Dashboard

**Goal:** Provide a complete operational interface.

### Tasks

- [x] Dashboard redesign. (the dashboard now starts with "Needs attention": domains at 80 % or more of their monthly quota, quotas used up, an unresponsive client, visitors waiting with no client, a failed component, or a failed health check, each linked to where it is fixed. Below it: six metrics in three columns, components as chips, traffic today by domain, domain status with a quota meter, and recent activity. Each part loads on its own: a part that cannot be read shows its own state and a retry, and the rest of the page stays. Refresh keeps the current content until the new content is ready. Checked with the panel rendered against test data (normal, empty and failing scenarios) in English and Spanish; the live server was restarted with the new assets.)
- [x] Domain management.
- [x] Client management.
- [x] Credential management.
- [x] Access policy management.
- [x] Traffic management. (the "Traffic and requests" screen starts with "Traffic by domain": each domain's use this month against its quota, with a meter that turns amber at 80 % and red at 100 %, its bandwidth limit, and whether it is enabled; sorted by use, searchable, with links to its settings. Changing a quota or bandwidth is still done in the domain's settings, not from this table. Each domain is read with its own request, so a long list means many requests; a single summary endpoint would be the next step.)
- [x] Connection management.
- [x] Server health. (the dashboard shows "Server healthy" from `/health`; `/ready` gives the reasons when not ready.)
- [x] Database health. (`/health` checks the database; the dashboard lists it under "Component status", and `/health` answers 503 naming the failed check. Tested in revision item 72.)
- [x] Request history. (the "Traffic and requests" page lists finished requests with filters by domain, port, method, status class and date; 7-day record. Tests: `TestRequestsFilterByDomain`, `TestRequestLogFiltersByDomainAndLimit`.)
- [x] Error history. (the same page filters to 4xx and 5xx and shows the share of errors among the requests shown.)
- [x] Responsive design. (below 860 px the sidebar becomes a drawer opened from a menu button; it closes on the backdrop, Escape, or a choice of screen, and returns focus to the button. Metrics show two per row on phones. Tables scroll sideways with their first column kept in view, and values stay on one line. Checked at 390 px and 1280 px.)
- [x] Improved UX states. (loading, error and empty states on the dashboard and the traffic screen, each with the next step; a failed session check now shows a button instead of reloading the page forever, which it used to do; a Refresh that does not blink. Still open from the UX list: dark theme, and copyable configuration and credentials.)

**Deliverable:** Fully operational administrative dashboard.

---

## Milestone 5 — Observability

**Goal:** Provide sufficient visibility for production operation.

### Tasks

- [x] Prometheus endpoint. (`GET /metrics`, see section 3.5)
- [x] Structured logging. (`logging: format: json`, see section 3.5)
- [x] Health endpoints. (`/health`, with the database check)
- [x] Readiness endpoints. (`GET /ready`, see section 3.5 "Readiness checks": 200 when ready; 503 naming the condition when draining or when a dependency is down. Checked live: 200 with no reasons. Tests: `TestReadyWhenNothingIsUnmet`, `TestNotReadyWhenDraining`, `TestNotReadyNamesTheDownDependency`)
- [x] Connection metrics. (visitor connections open, connected clients, active sessions, refusals, setup failures)
- [x] Traffic metrics. (bytes per domain since start)
- [x] Error metrics. (responses by status class, 504s, refusals and setup failures by reason)
- [x] Latency metrics. (connection latency and tunnel latency histograms)
- [x] Resource metrics. (CPU time, heap in use, goroutines)
- [x] Alerting documentation. (README, "Métricas, readiness y alertas")
- [x] Grafana dashboard examples. (`examples/grafana/`: a Prometheus and Grafana `docker compose` setup and the "Lipstick overview" dashboard, 23 panels over the server's `/metrics`, with the alert rules loaded. Checked with Docker: Prometheus scrapes the server (target UP), all 20 dashboard queries evaluate without error, and Grafana loads the dashboard from its provisioning. Not checked: looking at the rendered panels in a browser. Only one server, as the metrics are per process)

**Deliverable:** Operational observability baseline.

---

## Milestone 6 — Stable Release

**Goal:** Release Lipstick 1.0.0.

### Tasks

- [ ] Complete security baseline.
- [ ] Complete reliability baseline.
- [ ] Complete installation workflow.
- [ ] Complete administration dashboard.
- [ ] Complete observability baseline.
- [ ] Review documentation.
- [ ] Publish changelog.
- [ ] Define versioning policy.
- [ ] Define support policy.
- [ ] Define upgrade policy.
- [ ] Define compatibility matrix.
- [ ] Publish release binaries.
- [ ] Publish Docker images.
- [ ] Publish deployment examples.
- [ ] Perform final regression testing.

**Deliverable:** Lipstick 1.0.0 stable release.

---

# 5. What Should Not Be Prioritized Yet

The following features should not be prioritized before the productization milestones:

- Kubernetes integration.
- A complete distributed cluster architecture.
- Mobile applications.
- Multi-tenant SaaS infrastructure.
- Global deployment infrastructure.
- Rewriting the project in another language.
- Adding protocols without a concrete use case.
- Excessive configuration options.
- Complex deployment automation for every platform.
- Building a large ecosystem of integrations.

The focus should remain on the existing core capabilities.

---

# 6. Definition of Product Readiness

Lipstick should be considered ready for its initial stable release when a user can:

1. Install Lipstick using documented instructions.
2. Configure a server.
3. Create a domain.
4. Configure and install a client.
5. Publish a local service.
6. Protect the exposed service.
7. Monitor connections and traffic.
8. Diagnose common errors.
9. Upgrade the installation.
10. Recover from normal network failures without manual intervention.

Additional requirements:

- Security limitations are documented.
- Critical security issues are resolved.
- Automated regression tests exist.
- Prolonged operation has been validated.
- Releases are reproducible.
- Installation is documented.
- Configuration changes are backward compatible where possible.
- The project has a clear versioning policy.

---

# 7. Recommended Priorities

| Priority | Workstream | Objective |
|---|---|---|
| P0 | Security | Protect public services and prevent abuse |
| P1 | Reliability | Make networking behavior predictable |
| P2 | Installation | Reduce deployment friction |
| P3 | Dashboard | Improve administration and UX |
| P4 | Observability | Improve diagnosis and operations |
| P5 | Scalability | Add distributed architecture when justified |

---

# 8. Final Recommendation

Lipstick already has a substantial technical foundation. The next phase should focus on productization rather than expanding its feature set.

The recommended sequence is:

**Security → Reliability → Installation → Administration → Observability → Stable Release**

The objective is to transform Lipstick from a technically capable networking project into a product that can be installed, operated, maintained, and trusted by users without requiring direct intervention from its developer.

The first target should be a controlled beta release with a clear security baseline, reliable operation, and a simple installation experience. Once those foundations are validated, Lipstick can progressively move toward a stable 1.0.0 release.