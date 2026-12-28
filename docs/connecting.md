---
title: Connecting to PostgreSQL
sort_rank: 3
---
# Connecting to PostgreSQL

## How the exporter connects

The exporter connects using a standard PostgreSQL [connection string / DSN](https://www.postgresql.org/docs/current/libpq-connect.html#LIBPQ-CONNSTRING), e.g. `postgresql://user:pass@host:5432/dbname?sslmode=disable`. Any parameter supported by [github.com/lib/pq](https://github.com/lib/pq) can be included in the DSN's query string (`sslmode`, `connect_timeout`, `application_name`, etc.).

Each scrape opens a connection using that DSN, runs the enabled collectors' queries, and closes it — the exporter keeps at most one open connection per configured target at a time. On each successful connection to a target, the exporter also detects the PostgreSQL server version, which determines which version-specific queries collectors use.

## Single-target mode (the default)

In single-target mode, the exporter scrapes one DSN configured at startup (via the `--datasource.*` flags or `DATA_SOURCE_NAME` — see [Secrets](secrets.md)) and always serves their metrics at `/metrics`. This is the typical deployment: one exporter process per database instance, usually as a sidecar.

## Multi-target mode (`/probe`)

For cases where running a sidecar isn't possible (for example, a SaaS-managed PostgreSQL instance) or not preferred, the exporter supports the [multi-target pattern](https://prometheus.io/docs/guides/multi-target-exporter/): a single exporter process can scrape many different servers, chosen per-request.

Send the target as a query parameter:

```
http://exporter:9187/probe?target=my-db-host:5432
```

Prometheus is typically configured to do this via relabeling so the target list can come from service discovery:

```yaml
scrape_configs:
  - job_name: 'postgres'
    static_configs:
      - targets:
        - server1:5432
        - server2:5432
    metrics_path: /probe
    params:
      auth_module: [foo]
    relabel_configs:
      - source_labels: [__address__]
        target_label: __param_target
      - source_labels: [__param_target]
        target_label: instance
      - target_label: __address__
        replacement: 127.0.0.1:9187 # the exporter's real host:port
```

Credentials for `/probe` targets come from an `auth_module` defined in the [config file](configuration.md#config-file), referenced via the `auth_module` query/HTTP parameter — this avoids putting usernames and passwords in the target URL.

The `collect[]` and `exclude[]` parameters described in [Selecting collectors per scrape](configuration.md#selecting-collectors-per-scrape) work on `/probe` too.

## Connection timeout

`--collection-timeout` (default `1m`) bounds how long a scrape is allowed to take before the exporter drops the connection. This protects against connections piling up if the database is slow to respond (e.g. during a large DDL operation holding locks). Values less than `1ms` are invalid.

By default it is a single exporter-wide setting: the `scrape_timeout` of a Prometheus job is not used. When several jobs scrape the same exporter with different timeouts, for example with [per-scrape collector selection](configuration.md#selecting-collectors-per-scrape), set it a little below the longest `scrape_timeout`. If PostgreSQL is slow, the shorter jobs then time out as a whole instead of returning partial results.

With `--collection-timeout.use-scrape-timeout`, each scrape is bounded by the `X-Prometheus-Scrape-Timeout-Seconds` header that Prometheus sends, minus `--timeout-offset` (default `250ms`), and `--collection-timeout` only caps it. At most half of the scrape timeout is subtracted, so a `scrape_timeout` close to or below the offset still leaves time to collect. Every job then gets its own timeout, and a slow scrape returns the collectors that finished in time instead of failing as a whole. This applies to `/metrics` and `/probe`, with or without `collect[]` and `exclude[]`. On `/metrics`, the legacy exporter (`pg_up`, default metrics, `queries.yaml`) still uses `--collection-timeout`, so a slow query there can delay the whole scrape; `collect[]` scrapes do not run it. Without the header, or with an invalid one, `--collection-timeout` is used.

## Running against non-superusers or unusual variants

- Non-superuser connections need specific grants — see [Database Permissions](database-permissions.md).
