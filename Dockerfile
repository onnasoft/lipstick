# Build stage: compile the server (lipstickd) and the administration tool (lipstick). The
# client is built separately, on the machine where the local service runs.
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/lipstickd ./server \
 && CGO_ENABLED=0 go build -trimpath -o /out/lipstick ./cli \
 && mkdir -p /out/etc-lipstick /out/var-lib-lipstick

# Runtime stage: a small Debian base with the PostgreSQL client. The client is needed
# because the server copies the database with pg_dump before applying migrations that
# change data; without it the server refuses to upgrade a populated database. The client
# is version 17, which can dump a PostgreSQL 16 server (the one in the compose file). The
# server runs as uid 65532 and has no shell login.
FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends postgresql-client ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/lipstickd /usr/local/bin/lipstickd
COPY --from=build /out/lipstick /usr/local/bin/lipstick

# Two directories the server writes to, both owned by uid 65532:
#   /etc/lipstick     the configuration (config.yml), mounted read-only by the compose file
#   /var/lib/lipstick the working directory: secret.key, backups/ and certs/ live here,
#                     so mount a volume on it to keep them when the container is replaced.
# The server reads relative paths in config.yml from the config file's directory, but
# secret.key and backup_dir from the working directory, so the working directory is
# set here and the default config points the certificates at /var/lib/lipstick too.
COPY --from=build --chown=65532:65532 /out/etc-lipstick /etc/lipstick
COPY --from=build --chown=65532:65532 /out/var-lib-lipstick /var/lib/lipstick
WORKDIR /var/lib/lipstick

# The admin API listens on 127.0.0.1 inside the container by default, so it is not
# reachable from the host. Use `docker compose run` for the admin accounts (deploy/README.md).
EXPOSE 5050

USER 65532:65532
ENTRYPOINT ["/usr/local/bin/lipstickd"]
CMD ["-c", "/etc/lipstick/config.yml"]
