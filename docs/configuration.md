---
title: Configuring the Exporter
nav_title: Configuration
sort_rank: 5
---
# Configuring the Exporter

The exporter is configured through a combination of command-line flags, environment variables, and (optionally) a YAML config file. This page covers the operator-facing settings; database connection and credentials are covered separately in [Connecting to PostgreSQL](connecting.md) and [Secrets](secrets.md).

## Collectors

Metrics are grouped into collectors, each enabled or disabled independently with `--collector.<name>` / `--no-collector.<name>`. Most collectors map directly onto one of PostgreSQL's own statistics views, so the [PostgreSQL monitoring documentation](https://www.postgresql.org/docs/current/monitoring-stats.html) is the reference for what the underlying numbers mean.

The defaults are a reasonable starting point for a general-purpose server. Collectors are off by default when they're expensive, produce high-cardinality metrics, need a specific PostgreSQL version, or require an extension to be installed.

### Connections and activity

| Collector | Default | What it tells you |
|---|---|---|
| `stat_activity` | enabled | Backend counts and the longest running transaction, broken down by database, state, user, application name, backend type, and wait event. The main source of "how busy is this server and what is it waiting on". From `pg_stat_activity`. |
| `locks` | enabled | Number of locks per database, by lock mode (`accesssharelock`, `rowexclusivelock`, …). Spot lock pile-ups. Granted locks are counted for `pg_locks.database`, so granted locks on transaction IDs, virtual transaction IDs and shared objects, which have no database of their own, are not counted. Requests that are still waiting, such as a row-lock wait on another transaction, are counted for the database of the waiting session. From `pg_locks` and `pg_stat_get_activity()`. |
| `roles` | enabled | Per-role connection limit (`rolconnlimit`). Cheap; useful to alert when a role approaches its cap. From `pg_roles`. |
| `long_running_transactions` | disabled | Count of open non-idle transactions and the age of the oldest, excluding autovacuum. A long-lived transaction blocks vacuum and holds back the xmin horizon, so this is worth turning on. |
| `process_idle` | disabled | Histogram of how long idle connections have been idle, by state and application name. Finds connection-pool leaks and `idle in transaction` sessions. |
| `aurora_stat_system_waits` | disabled | **Amazon Aurora PostgreSQL only.** Per wait event, by type: how many times the instance waited for it and the total time spent waiting, in seconds, since the instance started. Only events that have occurred are reported. From `aurora_stat_system_waits()`, with names from `aurora_stat_wait_type()` and `aurora_stat_wait_event()`. The `wait_event_id` label keeps apart events that Aurora gives the same name, such as the two `LogicalSyncStateChange` IPC events in Aurora PostgreSQL 16.15, so group by it rather than by `wait_event` alone. On non-Aurora servers, or where these functions don't exist, it reports nothing. |

The long_running_transactions collector can be customized with the `--collector.long_running_transactions.threshold` flag, which sets the age at which a transaction is considered long-running. The default is 1 minute (1m).

### Database-level statistics

| Collector | Default | What it tells you |
|---|---|---|
| `stat_database` | enabled | Per-database counters: commits and rollbacks, blocks read from disk vs. found in shared buffers (cache hit ratio), tuples returned/fetched/inserted/updated/deleted, conflicts, deadlocks, temp files and bytes, and I/O timings. The workhorse collector. From `pg_stat_database`. |
| `version` | enabled | The `pg_static` metric: constant 1 with the full `version()` string and the parsed `short_version` as labels. |
| `database` | enabled | Per-database on-disk size and connection limit. Note that it calls `pg_database_size()` once per database on every scrape, which gets expensive with many or very large databases. |
| `stat_user_tables` | enabled | Per-table: sequential vs. index scans, rows inserted/updated/deleted, live and dead tuple counts, rows modified since last analyze, last vacuum/analyze times and counts, and table and index size. How you find missing indexes and tables that aren't being vacuumed. From `pg_stat_user_tables`. |
| `statio_user_tables` | enabled | Per-table block I/O: heap, index, and TOAST blocks read from disk vs. served from shared buffers. From `pg_statio_user_tables`. |
| `statio_user_indexes` | disabled | The same read/hit split per *index* rather than per table. Off by default because it emits a series per index, which adds up quickly on large schemas. From `pg_statio_user_indexes`. |
| `aurora_stat_database` | disabled | **Amazon Aurora PostgreSQL only.** Per database: where block reads came from — Aurora storage, the Optimized Reads cache, or local storage — and the time spent on each (with `track_io_timing` on). Adds to `stat_database` rather than repeating it. Requires Aurora PostgreSQL 14.9, 15.4 or later; on older versions and on non-Aurora servers it reports nothing. From `aurora_stat_database()`. |
| `aurora_stat_dml_activity` | disabled | **Amazon Aurora PostgreSQL only.** Per database: the number and total time of successful `SELECT`, `INSERT`, `UPDATE` and `DELETE` operations. Divide the two rates for the average latency per operation. On non-Aurora servers it reports nothing. From `aurora_stat_dml_activity()`. |
| `aurora_stat_get_db_commit_latency` | disabled | **Amazon Aurora PostgreSQL only.** Per database: total time spent committing transactions, from the commit request until the client receives the acknowledgement. Divide its rate by the commit rate from `stat_database` for the average commit latency. On non-Aurora servers it reports nothing. From `aurora_stat_get_db_commit_latency()`. |

The per-table and per-index collectors scale with your schema — one set of series per table or index, per database scraped. On a database with thousands of tables this is the first place to look if the exporter's cardinality becomes a problem.

### Vacuum and wraparound

| Collector | Default | What it tells you |
|---|---|---|
| `stat_progress_vacuum` | enabled | Vacuums currently in flight: which phase they're in, heap blocks total/scanned/vacuumed, index vacuum passes, and dead tuple counts. Answers "is this vacuum making progress?". From `pg_stat_progress_vacuum`. |
| `stat_activity_autovacuum` | disabled | The start time of each running autovacuum worker, labeled by the database, schema, and relation it's working on. Shows autovacuum workers that have been stuck for hours. |
| `database_wraparound` | disabled | Age of `datfrozenxid` and `datminmxid` per database. This is the early warning for transaction ID wraparound — worth enabling on any database with high write volume. |

The `database_wraparound` gauges `pg_database_wraparound_age_datfrozenxid`
and `pg_database_wraparound_age_datminmxid` report transaction ID and
MultiXact ID counts, respectively. They are not elapsed time. The former
`_seconds` names remain available as deprecated aliases with the same values
and `datname` labels; update dashboards and alerts to use the names without
`_seconds`.

### Replication and WAL

| Collector | Default | What it tells you |
|---|---|---|
| `replication` | enabled | Whether this instance is a replica, and if so how far behind it is replaying (in seconds). The simplest replication-lag signal. Amazon Aurora PostgreSQL doesn't support `pg_last_xact_replay_timestamp()` and `pg_last_wal_receive_lsn()`, so there it reports only whether the instance is a replica; the `aurora_replica_status` collector reports the replica lag. |
| `stat_progress_basebackup` | disabled | Progress per active backup PID from `pg_stat_progress_basebackup` on PostgreSQL 13+. See [Base backup progress](#base-backup-progress). |
| `stat_replication` | enabled | Seen from the primary: for each connected standby, how many WAL bytes it is behind on sent/written/flushed/replayed, plus the primary's current WAL position. From `pg_stat_replication`. |
| `replication_slots` | enabled | Per slot: whether it's active, and how much WAL the slot is holding back. An inactive slot quietly retaining WAL is a classic way to fill a disk. On PostgreSQL 17+ it also reports whether a logical slot was invalidated by a conflict with recovery, when the slot became inactive, and whether it is a failover slot or was synced from a primary. From `pg_replication_slots`. |
| `stat_archiver` | enabled | WAL archiving: count of archived and failed segments, and seconds since the last successful archive. Catches a broken `archive_command` before it fills `pg_wal`. From `pg_stat_archiver`. |
| `wal` | enabled | Number of WAL segment files and their total size on disk, via `pg_ls_waldir()`. On Amazon Aurora PostgreSQL versions that don't support `pg_ls_waldir()`, it reports nothing. |
| `stat_wal` | enabled | WAL generation totals: records, full-page images, bytes, and times WAL buffers became full. PostgreSQL 19+ also reports the bytes used by full-page images as `pg_stat_wal_fpi_bytes_total`. On PostgreSQL 14–17 it also reports WAL write and sync counts. It reports their timings when `track_wal_io_timing` is enabled. Starting with PostgreSQL 18, enable `stat_io` for WAL write and sync statistics from `pg_stat_io` (rows with `object="wal"`). **PostgreSQL 14+ only.** From `pg_stat_wal`. |
| `stat_wal_receiver` | disabled | Seen from a standby: the WAL receiver's LSNs, timeline, upstream node, and last message send/receipt times. Enable this on replicas for a view of the receiving side. From `pg_stat_wal_receiver`. |
| `xlog_location` | disabled | Current WAL write position (or replay position on a replica) as a byte offset. Superseded by `stat_replication`; retained for old setups and pre-10 servers. |
| `aurora_global_db_instance_status` | disabled | **Amazon Aurora PostgreSQL only.** For each instance, including the cross-Region replicas of an Aurora global database: how far it lags behind the writer, in seconds. On non-Aurora servers it reports nothing. From `aurora_global_db_instance_status()`. |
| `aurora_global_db_status` | disabled | **Amazon Aurora PostgreSQL only.** For each secondary cluster of an Aurora global database, by AWS Region: storage (durability) lag and recovery point objective (RPO) lag behind the primary cluster, in seconds. On non-Aurora servers it reports nothing. From `aurora_global_db_status()`. |
| `aurora_replica_status` | disabled | **Amazon Aurora PostgreSQL only.** For each instance in the cluster: replica lag behind the writer, replay latency, and pending page reads. On non-Aurora servers it reports nothing. From `aurora_replica_status()`. |
| `aurora_stat_logical_wal_cache` | disabled | **Amazon Aurora PostgreSQL only.** Per logical replication slot: WAL cache hits, misses, and read requests. Requires Aurora PostgreSQL 11.17, 12.12, 13.8, 14.7, 15.2 or later; on older versions, on readers (Aurora Replicas), where the function isn't supported, and on non-Aurora servers it reports nothing. From `aurora_stat_logical_wal_cache()`. |

#### Base backup progress

Enable `--collector.stat_progress_basebackup` on the server sending the backup.
Grant `pg_read_all_stats` or `pg_monitor` to see other roles' backups. Rows with
a hidden phase are skipped. Older servers and idle servers emit no samples.

Each gauge identifies the sending process by `pid`. Only the phase gauge also
has a `phase` label. It reports 1 for the current PostgreSQL phase, so two
backups in the same phase remain distinguishable.

| Gauge | Meaning |
|---|---|
| `pg_stat_progress_basebackup_phase` | Current phase of this backup |
| `pg_stat_progress_basebackup_estimated_bytes` | Estimated backup size, which can change as streaming progresses |
| `pg_stat_progress_basebackup_streamed_bytes` | Bytes streamed so far |
| `pg_stat_progress_basebackup_tablespaces` | Tablespaces to stream |
| `pg_stat_progress_basebackup_tablespaces_streamed` | Tablespaces streamed so far |

A NULL value omits only that gauge for that PID. For example, an unknown size
leaves `estimated_bytes` absent while `streamed_bytes` still tracks progress.

Each active backup produces up to five samples per scrape. New PIDs create
new time series, and each phase change creates another phase series. Frequent
backups can cause high series churn over the retention period. Samples stop
when the backup ends. PostgreSQL can reuse PIDs, so a PID is not a permanent
backup identifier.

### Checkpoints, buffers, and I/O

| Collector | Default | What it tells you |
|---|---|---|
| `stat_bgwriter` | enabled | Background writer activity: buffers it wrote, `maxwritten_clean` stops, and buffers allocated. On PostgreSQL 16 and earlier it additionally reports checkpoint counts, checkpoint write/sync timings, and buffers written directly by backends. PostgreSQL 17 moved those columns out of `pg_stat_bgwriter` — the checkpoint ones are available from `stat_checkpointer`, the backend-write ones live in `pg_stat_io`, collected by `stat_io`. From `pg_stat_bgwriter`. |
| `stat_checkpointer` | disabled | Checkpoints and restartpoints: timed vs. requested counts, write and sync time, and buffers written. **PostgreSQL 17+ only** — on older servers the collector logs a warning and reports nothing. Enable it on 17+ to replace the checkpoint metrics that used to come from `stat_bgwriter`. From `pg_stat_checkpointer`. |
| `buffercache_summary` | disabled | Shared buffer pool usage: used, unused, dirty, and pinned buffers plus average usage count. Requires `CREATE EXTENSION pg_buffercache` and PostgreSQL 16+ — see [Database Permissions](database-permissions.md#extension-specific-collectors). |
| `stat_io` | disabled | Cluster-wide I/O by backend type, object, and context: read, write, writeback, extend, and fsync counts and timings, buffer hits, evictions, and reuses, plus bytes read/written/extended on PostgreSQL 18+. Operations that do not apply to a combination are omitted rather than reported as zero. Relation I/O timings are exported only when `track_io_timing` is enabled. WAL I/O timings on PostgreSQL 18+ are exported only when `track_wal_io_timing` is enabled. Off by default because it emits several hundred series. **PostgreSQL 16+ only.** From `pg_stat_io`. |
| `stat_slru` | disabled | For each SLRU cache (the small caches for transaction status, subtransactions, multixacts, commit timestamps, and similar data): blocks zeroed, hit, read, written, and checked for existence, plus flushes, truncates, and the time of the last reset. A high rate of reads relative to hits may indicate that the SLRU cache is too small. PostgreSQL 17 renamed the caches, for example `Xact` to `transaction` and `MultiXactMember` to `multixact_member`, so the `name` label values change at that version. **PostgreSQL 13+ only.** From `pg_stat_slru`. |
| `aurora_stat_bgwriter` | disabled | **Amazon Aurora PostgreSQL only.** Data blocks written to the Optimized Reads cache and the time spent writing them (with `track_io_timing` on). Adds to `stat_bgwriter` rather than repeating it. Requires Aurora PostgreSQL 14.9, 15.4 or later; on older versions and on non-Aurora servers it reports nothing. From `aurora_stat_bgwriter()`. |
| `aurora_stat_optimized_reads_cache` | disabled | **Amazon Aurora PostgreSQL only.** Total and used size of the Optimized Reads cache, which instance classes with local NVMe storage keep there. Requires Aurora PostgreSQL 14.9, 15.4 or later; on older versions, on instances without the Optimized Reads cache and on non-Aurora servers it reports nothing. From `aurora_stat_optimized_reads_cache()`. |

### Server and query-level

| Collector | Default | What it tells you |
|---|---|---|
| `settings` | enabled | Every boolean, integer, and real setting in `pg_settings`, exported as a metric, plus a `pg_settings_pending_restart` gauge for settings of any type that have been changed but only take effect after a server restart. Makes server configuration queryable and configuration drift alertable. |
| `postmaster` | disabled | The server process start time, as a Unix timestamp. Use it to derive uptime and to detect unplanned restarts. |
| `stat_statements` | disabled | Per-query aggregates: call counts, total execution time, rows returned, and block read/write time. The most direct way to find your slowest and most frequent queries. Requires the `pg_stat_statements` extension, and it is the highest-cardinality collector here — one series set per distinct query. From `pg_stat_statements`. |
| `aurora_instance` | disabled | **Amazon Aurora PostgreSQL only.** `pg_aurora_instance_info` with value 1, labeled by the instance the exporter is connected to (`server_id`, as in `aurora_replica_status`) and the Aurora version. It shows which instance a cluster endpoint points to, e.g. after a failover. Requires Aurora PostgreSQL 13.7, 12.11, 11.16, 10.21 or later; on older versions and on non-Aurora servers it reports nothing. From `aurora_db_instance_identifier()` and `aurora_version()`. |

By default `stat_statements` labels its metrics with the query ID only, not the query text. Its sub-flags control that and bound how much it emits:

| Flag | Default | Effect |
|---|---|---|
| `--collector.stat_statements.include_query` | off | Emits an extra `pg_stat_statements_query_id` metric mapping each query ID to its query text, so you can join IDs back to queries. Off by default because the text may contain literals from your queries. |
| `--collector.stat_statements.query_length` | 120 | Maximum length of the query text above, in characters. |
| `--collector.stat_statements.limit` | 100 | Maximum number of statements returned per scrape, ordered by total execution time. The main lever on cardinality. |
| `--collector.stat_statements.exclude_databases` | none | Comma-separated database names to skip. |
| `--collector.stat_statements.exclude_users` | none | Comma-separated user names to skip — useful for excluding the monitoring role's own queries. |

Collectors fail independently: if one errors — a missing extension, an unsupported version, insufficient privileges — its metrics are absent and the error is logged, but the rest of the scrape still succeeds.

Run `postgres_exporter --help` for the exact, current list of flags — new collectors are added over time and these tables can drift.

## Selecting collectors per scrape

A single scrape can be restricted to a subset of the enabled collectors with the `collect[]` and `exclude[]` URL parameters, on both `/metrics` and `/probe`. Collectors are named as in their `--collector.<name>` flags. Use it to scrape an expensive collector such as `stat_statements` from a separate Prometheus job with a longer `scrape_interval`. Example for an exporter started with `--collector.stat_statements --collection-timeout=50s`:

```yaml
scrape_configs:
  - job_name: 'postgres'
    scrape_interval: 30s
    params:
      exclude[]: [stat_statements]
    static_configs:
      - targets: ['127.0.0.1:9187']
  - job_name: 'postgres_stat_statements'
    scrape_interval: 5m
    scrape_timeout: 1m
    params:
      collect[]: [stat_statements]
    static_configs:
      - targets: ['127.0.0.1:9187']
```

- `collect[]` runs only the listed collectors and skips the legacy metrics, including `pg_up`. Naming an unknown collector, or one disabled by flags, fails the scrape with `400 Bad Request`. If PostgreSQL is unreachable, such a scrape still succeeds without PostgreSQL metrics, so alert on `pg_up` from the job that uses `exclude[]` or no filter.
- `exclude[]` runs every other enabled collector, together with the legacy metrics. Unknown names are ignored with a warning and counted in `pg_scrape_exclude_unknown_collectors`, so that a collector renamed or removed in a later release cannot take every metric of a target offline. Alert on it to catch typos:

  ```yaml
  - alert: PostgresExporterUnknownExcludedCollector
    expr: pg_scrape_exclude_unknown_collectors > 0
    for: 15m
  ```

- The two parameters cannot be combined, and excluding every enabled collector is an error.
- On `/metrics`, the filter does not affect the exporter's own metrics (`go_*`, `process_*`, `postgres_exporter_*`).

`--collection-timeout` still applies to every scrape — see [Connecting](connecting.md#connection-timeout).

## Common flags

Flags specific to this exporter:

| Flag | Purpose |
|---|---|
| `--config.file` | Path to the [config file](#config-file). Default `postgres_exporter.yml`. |
| `--collection-timeout` | Per-scrape timeout. Default `1m`. See [Connecting](connecting.md#connection-timeout). |
| `--wrap-large-counters` | Wrap 64-bit counters at 2^53 to avoid floating point rounding. Default `true`. |

### Flags from the Prometheus toolkit

The exporter's HTTP server is provided by [exporter-toolkit](https://github.com/prometheus/exporter-toolkit), which is shared across Prometheus exporters — so these flags behave the same way here as in `node_exporter` and friends, and the toolkit's own documentation is the authoritative reference:

| Flag | Purpose |
|---|---|
| `--web.telemetry-path` | Metrics path. Default `/metrics`. |
| `--web.max-requests` | Maximum concurrent scrapes per endpoint, independently for the metrics path and `/probe`. Default `40`; excess requests receive HTTP 503. Set `0` for no limit. Reload and debug endpoints are not limited. |
| `--web.disable-exporter-metrics` | Exclude Go, process, and `postgres_exporter_build_info` metrics. PostgreSQL scrape-status and config-reload metrics remain available. Default `false`. |
| `--web.listen-address` | Address to serve on. Default `:9187`. Repeatable, to listen on several addresses (e.g. `--web.listen-address=:9187 --web.listen-address=[::1]:9187`). |
| `--web.config.file` | Enables TLS and/or basic auth on the exporter's own HTTP server. File format: [web-configuration.md](https://github.com/prometheus/exporter-toolkit/blob/master/docs/web-configuration.md). See also [Secrets](secrets.md#exporter-http-endpoint). |
| `--web.systemd-socket` | Use systemd socket activation instead of binding a port. Linux only — the flag doesn't exist on other platforms. |

Logging flags come from the shared [`prometheus/common`](https://github.com/prometheus/common) library and are likewise common to all exporters:

| Flag | Purpose |
|---|---|
| `--log.level` | Logging verbosity: `debug`, `info` (default), `warn`, or `error`. |
| `--log.format` | Log output format: `logfmt` (default) or `json`. |

The `PG_EXPORTER_*` environment variables are deprecated in favor of their command-line flags and will be removed in postgres_exporter v0.22.0. A nonempty environment variable produces a startup warning naming its replacement flag, unless that flag is set explicitly. An explicit flag always wins over the corresponding environment variable. The full list is in the [main README](../README.md#flags).

## Config file

The config file (`--config.file`, default `postgres_exporter.yml`) is only needed for [multi-target `/probe`](connecting.md#multi-target-mode-probe) authentication — single-target deployments generally don't need one.

```yaml
auth_modules:
  foo: # referenced as ?auth_module=foo on /probe requests
    type: userpass
    userpass:
      username: monitoring_user
      password: monitoring_password
    options:
      # merged into the DSN as key=value query parameters
      sslmode: require
```

The configuration file can be reloaded without restarting the exporter. Send a `SIGHUP` signal to the process or make a `POST` request to `/-/reload`.

A successful reload replaces the current configuration. If the new configuration cannot be read or parsed, the existing configuration remains active. In that case, `POST /-/reload` returns a non-2xx response and a `SIGHUP` reload logs the error.

## Deprecated options

These remain for backward compatibility but shouldn't be used in new deployments:

- `--auto-discover-databases`, `--exclude-databases`, `--include-databases` — dynamically discovers and scrapes every database on a server. Prefer explicitly listing DSNs.
- `--extend.query-path` — custom queries defined in a YAML file (see `queries.yaml` for the format), for metrics not covered by a built-in collector.
- `--disable-default-metrics` — turns off every built-in collector, leaving only `--extend.query-path` queries. Mainly useful for unsupported PostgreSQL variants (e.g. Greenplum) or very old versions.
- `--constantLabels` — static `label=value` pairs applied to every metric.
