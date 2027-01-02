---
title: Secrets
sort_rank: 6
---
# Secrets

There are several ways to supply the database credentials the exporter connects with, and separately, ways to protect the exporter's own HTTP endpoint. Prefer file-based secrets over plain environment variables where your deployment tooling supports it (e.g. Kubernetes Secrets mounted as files, Docker secrets, Vault agent templates) — environment variables are visible to anything that can read the process's environment (e.g. `/proc/<pid>/environ`, `docker inspect`).

## Database credentials

The exporter resolves the connection to use in this order, first match wins:

1. **`DATA_SOURCE_NAME`** — a full DSN (or comma-separated list of DSNs), credentials included. Simplest, but the password ends up in the environment.
2. **`--datasource.user-file` / `--datasource.pass-file`** — file paths; the exporter reads the username/password from these files at startup. Use this to keep the password out of the environment entirely.
3. **`DATA_SOURCE_USER` / `DATA_SOURCE_PASS`** — plain environment variables, used only if the corresponding file flag isn't set.

The host/port/database/query-string portion is supplied separately via `--datasource.uri` (or `--datasource.uri-file`, which takes precedence), which never contains credentials. If `DATA_SOURCE_NAME` is set it wins outright and the `--datasource.*` flags are ignored. For each setting, a flag takes precedence over its deprecated `DATA_SOURCE_*` environment variable.

The username and password have no flag on purpose: flags are readable via `/proc/<pid>/cmdline` and, on Kubernetes, through the API. The `-file` flags pass only a path, so the secret itself never reaches the command line.

Recommended for anything beyond local testing:

```bash
docker run \
  -e DATA_SOURCE_USER=postgres_exporter \
  -v /path/to/pg_password:/run/secrets/pg_password:ro \
  quay.io/prometheuscommunity/postgres-exporter \
  --datasource.uri="my-postgres-host:5432/postgres?sslmode=require" \
  --datasource.pass-file=/run/secrets/pg_password
```

The mounted secret file must be readable by the container's uid/gid (`65534` in the official image — see [Docker Images](docker.md)).

The `DATA_SOURCE_URI`, `DATA_SOURCE_URI_FILE`, `DATA_SOURCE_USER_FILE` and `DATA_SOURCE_PASS_FILE` environment variables still work and are used when the matching flag is unset, but they are deprecated and will be removed in v0.22.0. `DATA_SOURCE_NAME`, `DATA_SOURCE_USER` and `DATA_SOURCE_PASS` are not deprecated.

### Multi-target (`/probe`) credentials

For the multi-target `/probe` endpoint, credentials are defined in the [config file](configuration.md#config-file) under `auth_modules` instead of environment variables, and selected per-request via `?auth_module=<name>`:

```yaml
auth_modules:
  prod:
    type: userpass
    userpass:
      username: monitoring_user
      password: monitoring_password
    options:
      # merged into the target's DSN as key=value query parameters
      sslmode: require
      # bound the connection attempt, in seconds
      connect_timeout: "5"
```

The `options` block is merged into the target's DSN, so any `lib/pq`-supported parameter works there. `connect_timeout` is recommended: it bounds the connection attempt itself, which `--collection-timeout` alone does not — see [Connecting to PostgreSQL](connecting.md#connection-timeout).

This keeps credentials out of Prometheus's target list and scrape URLs (which otherwise show up in Prometheus's UI and logs). See [Connecting to PostgreSQL](connecting.md#multi-target-mode-probe) for the full request flow. Note that the config file itself contains plaintext passwords, so its file permissions and any secrets-management layer around it (e.g. templating it from Vault) matter just as much as protecting the file behind `--datasource.pass-file`.

## Exporter HTTP endpoint

By default, `/metrics` is served over plain HTTP with no authentication — anyone who can reach the port can read your database metrics (which include things like query text, if `stat_statements.include_query` is enabled). Use `--web.config.file` to add TLS and/or HTTP basic auth to the exporter's own listener:

```bash
./postgres_exporter --web.config.file=web-config.yml
```

The file format (certificate paths, basic auth username/bcrypt-hashed password) is documented in the [exporter-toolkit web-configuration docs](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md). In most setups it's simpler to leave this endpoint on plain HTTP and restrict network access instead (firewall rules, a private network, or a reverse proxy that terminates TLS/auth) — but `--web.config.file` is there if you need the exporter to handle it directly.

## Connection-level encryption

`sslmode` (and any other `lib/pq`-supported parameter) is set as part of the DSN's query string — see [Connecting to PostgreSQL](connecting.md). At minimum, use `sslmode=require` (or stricter, e.g. `verify-full`) for connections that cross a network boundary; `sslmode=disable` is only appropriate for connections over a trusted local socket, as in the getting-started examples.
