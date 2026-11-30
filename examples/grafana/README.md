# Grafana dashboard for Lipstick

A Prometheus and Grafana setup that reads the server's `GET /metrics` and shows the
"Lipstick overview" dashboard: readiness, connected clients and sessions, traffic per domain,
visitor and tunnel latency, HTTP responses, refusals, setup failures, reconnections, and process
resources. The alert rules in `../prometheus/lipstick-alerts.yml` are loaded too.

## Start

Requires Docker with Compose.

```sh
cd examples/grafana
export GRAFANA_ADMIN_PASSWORD='choose-a-password'
docker compose up -d
```

- Grafana: http://localhost:3000 (user `admin`, the password above). Open "Lipstick overview".
- Prometheus: http://localhost:9090 (targets: `lipstick` should be `UP`).

Stop with `docker compose down`.

## Notes

- The admin listener, which serves `/metrics`, binds to `127.0.0.1:5051`. Prometheus must run
  on the same machine, so both containers use the host network. For Prometheus on another
  machine, expose the metrics through a proxy you control, not the admin port.
- The server's certificate is self-signed by default, so `prometheus/prometheus.yml` skips TLS
  verification. In production, set `tls_config.ca_file` to the CA that signed the certificate.
- Some panels show "No data" until the server has produced that event: for example refusals
  appear only after a refusal, and reconnections only after a tunnel came back.
- A `rate()` over a counter that first appears inside the window shows 0 until the next sample,
  which is normal Prometheus behaviour.
- The dashboard is provisioned read-only from `grafana/dashboards/`. Edit it in Grafana, then
  export the JSON and replace the file to keep the change.
