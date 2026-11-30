# Build stage: compile the server only. The client is built separately, on the
# machine where the local service runs.
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/lipstick ./server \
 && mkdir -p /out/etc-lipstick /out/var-lib-lipstick

# Runtime stage: no shell and no package manager, and it runs as a non-root user (uid 65532).
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/lipstick /usr/local/bin/lipstick

# Two directories the server writes to, both owned by the nonroot user:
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
# reachable from the host. Use `docker compose exec` / `run` for the admin accounts.
EXPOSE 5050 5051

USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/lipstick"]
CMD ["-c", "/etc/lipstick/config.yml"]
