<!-- next version -->

**WARNING: upgrading changes the `pg_static` metric.**
The default-enabled `version` collector drops the legacy `server` and
`--constantLabels` labels and emits one series for the first configured data
source instead of one per configured data source.
`--disable-default-metrics` no longer disables this metric. Update dashboards
and alerts that rely on the old series or labels, and use
`--no-collector.version` to disable it.

* [CHANGE] Move `pg_static` from the legacy exporter to the default-enabled `version` collector. Previously, it was emitted per configured data source with legacy labels. After upgrading, it is emitted once for the first configured data source without those labels.
* [CHANGE] Move the `pg_stat_database_conflicts_*` metrics from the legacy exporter path to a native `stat_database_conflicts` collector (enabled by default). Update dashboards and alerts for these differences:
  * The metrics are renamed to follow the Prometheus naming conventions, from `pg_stat_database_conflicts_confl_<name>` to `pg_stat_database_conflicts_<name>_total`, where `<name>` is `tablespace`, `lock`, `snapshot`, `bufferpin`, `deadlock` or, on PostgreSQL 16+, `active_logicalslot`. The old names are no longer exported.
  * The metrics keep the `datid` and `datname` labels but lose the `server` label and any `--constantLabels` labels.
  * With several DSNs, only the first one is reported, like every other server-scoped native collector. Previously each configured DSN was reported, with or without `--auto-discover-databases`.
  * The collector is controlled by `--[no-]collector.stat_database_conflicts` instead of `--disable-default-metrics`, and does not apply `--metric-prefix`.
  * Counters are wrapped at `2^53` unless `--no-wrap-large-counters` is set.
* [CHANGE] Deprecate `pg_stat_bgwriter_stats_reset_total`, `pg_stat_checkpointer_stats_reset_total`, and `pg_stat_database_stats_reset` in favor of their `_stats_reset_timestamp_seconds` gauges; the counters will be removed after v0.23.0, by @je4yfc in https://github.com/prometheus-community/postgres_exporter/pull/1416
* [FEATURE] Add `stat_wal` collector (enabled by default) exporting WAL generation statistics from `pg_stat_wal` on PostgreSQL 14+ by @JimStavr in https://github.com/prometheus-community/postgres_exporter/pull/1445
* [FEATURE] Add `stat_io` collector (disabled by default) exporting I/O statistics by backend type, object, and context from `pg_stat_io` on PostgreSQL 16+ by @JimStavr in https://github.com/prometheus-community/postgres_exporter/pull/1445
* [FEATURE] Add `collect[]` and `exclude[]` parameters to `/metrics` and `/probe` to select collectors per scrape. Unknown names in `exclude[]` are ignored and counted in the new `pg_scrape_exclude_unknown_collectors` metric. Scrape configs that already set these parameters, which were ignored until now, start filtering. #1481
* [FEATURE] Add `aurora_stat_system_waits` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1432
* [ENHANCEMENT] Skip connecting to discovered databases when no database-scoped collector is enabled #1481
* [BUGFIX] Expose `pg_stat_bgwriter`, `pg_stat_checkpointer`, and `pg_stat_database` statistics reset times as `_timestamp_seconds` gauges, omitting samples when PostgreSQL returns NULL, by @je4yfc in https://github.com/prometheus-community/postgres_exporter/pull/1416
* [BUGFIX] Report `pg_replication_lag_seconds` as 0 on a caught-up replica whose WAL receive position is behind the replay position while its WAL receiver is streaming, which happens after the WAL receiver restarts on an idle cluster (#1434) by @sarankumar1325 in https://github.com/prometheus-community/postgres_exporter/pull/1440
* [BUGFIX] Log only allowlisted DSN parameters (`host`, `hostaddr`, `port`, `user`, `dbname`, `service`, `application_name` and `sslmode`) in logged DSNs and redacted errors. Previously every other parameter was logged, including `sslkey`, which holds a PEM private key when `sslinline=true`, by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1466
* [BUGFIX] Redact the password of a `/probe` target in log lines. The `target` log field now holds the normalized DSN, by @hpedrorodrigues in https://github.com/prometheus-community/postgres_exporter/pull/1484
* [BUGFIX] `stat_wal_receiver`: export metrics with an empty `slot_name` when replicating without a replication slot instead of dropping them. by @hsdfat in https://github.com/prometheus-community/postgres_exporter/pull/1193

## 0.21.1 / 2026-11-18

* [CHANGE] Fix container image publishing #1469

## 0.21.0 / 2026-11-17

**WARNING: upgrading with large counters can cause a one-time false rate spike.**
Non-negative 64-bit counters are now wrapped at `2^53` by default so that
single-unit changes remain representable as `float64`. On the first scrape
after an upgrade, a previous value such as `2^53 + 1,234,567` becomes
`1,234,567`. Prometheus interprets that decrease as a counter reset and counts
the remainder as post-reset growth, so `rate()` and `increase()` can report a
large false spike for that evaluation window. Use
`--no-wrap-large-counters` to preserve the previous conversion during rollout;
enabling wrapping later will still create this one-time reset boundary.

**DEPRECATION: the `DATA_SOURCE_*` environment variables that now have a flag.**
Each one below keeps working and still takes effect when its flag is unset, but
the exporter logs a warning on startup and they will be removed in v0.22.0.

| Deprecated env var | Replacement |
| --- | --- |
| `DATA_SOURCE_URI` | `--datasource.uri` |
| `DATA_SOURCE_URI_FILE` | `--datasource.uri-file` |
| `DATA_SOURCE_USER_FILE` | `--datasource.user-file` |
| `DATA_SOURCE_PASS_FILE` | `--datasource.pass-file` |

`DATA_SOURCE_NAME`, `DATA_SOURCE_USER` and `DATA_SOURCE_PASS` are **not**
deprecated and get no flag: they carry secrets, and CLI flags are readable via
`/proc` and the Kubernetes API. Pass those by environment variable, or point
the `-file` flags at a mounted secret.

**DEPRECATION: the `PG_EXPORTER_*` environment variables.**
Each one below keeps working and still takes effect when its flag is unset, but
the exporter logs a warning on startup naming the flag to use instead. They
will be removed in v0.22.0.

| Deprecated env var | Replacement |
| --- | --- |
| `PG_EXPORTER_WEB_TELEMETRY_PATH` | `--web.telemetry-path` |
| `PG_EXPORTER_DISABLE_DEFAULT_METRICS` | `--disable-default-metrics` |
| `PG_EXPORTER_AUTO_DISCOVER_DATABASES` | `--auto-discover-databases` |
| `PG_EXPORTER_EXTEND_QUERY_PATH` | `--extend.query-path` |
| `PG_EXPORTER_CONSTANT_LABELS` | `--constantLabels` |
| `PG_EXPORTER_EXCLUDE_DATABASES` | `--exclude-databases` |
| `PG_EXPORTER_INCLUDE_DATABASES` | `--include-databases` |
| `PG_EXPORTER_METRIC_PREFIX` | `--metric-prefix` |
| `PG_EXPORTER_COLLECTION_TIMEOUT` | `--collection-timeout` |

* [CHANGE] Add `--datasource.*` CLI flags for the Postgres connection config and deprecate the `DATA_SOURCE_*` environment variables they replace by @nicolastakashi in https://github.com/prometheus-community/postgres_exporter/pull/1376
* [CHANGE] Wrap non-negative 64-bit counters at `2^53` to preserve single-unit precision by @gnanirahulnutakki in https://github.com/prometheus-community/postgres_exporter/pull/1351
* [CHANGE] Enforce concurrent scrape limits through `--web.max-requests` (default `40`), independently for the metrics and `/probe` endpoints, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1428. Previously, both endpoints allowed unlimited concurrent scrapes. After upgrading, requests exceeding the limit receive HTTP 503; multi-target deployments share one limit across all `/probe` targets, so setups that probe many targets can hit it. Set `--web.max-requests=0` to preserve the previous unlimited behavior.
* [CHANGE] stat_replication: add `pid` label to disambiguate replication connections that otherwise share identical labels by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1353
* [CHANGE] stat_activity_autovacuum: add `datname` and `schemaname` labels to disambiguate autovacuum workers that otherwise share a `relname` by @spicysharkco in https://github.com/prometheus-community/postgres_exporter/pull/1419
* [CHANGE] Deprecate `PG_EXPORTER_WEB_TELEMETRY_PATH` for removal in v0.22.0; use `--web.telemetry-path` instead, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1428. Until removal, the environment variable continues to set the metrics path when the flag is unset and logs a startup warning.
* [CHANGE] Deprecate the remaining `PG_EXPORTER_*` environment variables for removal in v0.22.0 in favor of their flags, with a startup warning when one is used, by @adityareddy-dev in https://github.com/prometheus-community/postgres_exporter/pull/1451
* [CHANGE] Drop all metrics from a collector that fails part way through a scrape, by @pujitha24 in https://github.com/prometheus-community/postgres_exporter/pull/1401. Previously, the metrics collected before the error were still exposed. The failure is still reported by `pg_scrape_collector_success`.
* [CHANGE] Run the database-scoped collectors (`stat_user_tables`, `statio_user_tables` and `statio_user_indexes`) against every configured database, and against every discovered database with `--auto-discover-databases`, by @mwimpelberg28 in https://github.com/prometheus-community/postgres_exporter/pull/1378. Previously, they only ran against the first one. This can noticeably increase the number of series on multi-database setups. `statio_user_indexes` metrics gain a `datname` label.
* [FEATURE] Add `--web.disable-exporter-metrics` to exclude Go, process, and `postgres_exporter_build_info` metrics while retaining PostgreSQL scrape-status and configuration-reload metrics, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1428, based on @nicolastakashi's work in https://github.com/prometheus-community/postgres_exporter/pull/1368.
* [FEATURE] Export `pg_settings.pending_restart` as `pg_settings_pending_restart{name}` from the `settings` collector by @MarcWort in https://github.com/prometheus-community/postgres_exporter/pull/1396
* [FEATURE] `replication_slots`: export `conflicting`, `inactive_since`, `failover` and `synced` from `pg_replication_slots` on PostgreSQL 17+ by @abd-ulbasit in https://github.com/prometheus-community/postgres_exporter/pull/1421
* [FEATURE] Reload the configuration file without restarting, through `POST /-/reload` or `SIGHUP`; if a reload fails, the last good configuration stays in use, by @Chaithanyanallamothu in https://github.com/prometheus-community/postgres_exporter/pull/1406
* [FEATURE] Make the exporter embeddable as a Go library: `collector.Runtime` runs the collectors of one exporter instance and the `config` package holds its configuration, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1330
* [FEATURE] Add `aurora_replica_status` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1311
* [FEATURE] Add `aurora_global_db_status` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1410
* [FEATURE] Add `aurora_stat_logical_wal_cache` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1414
* [FEATURE] Add `aurora_stat_database` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1425
* [FEATURE] Add `aurora_global_db_instance_status` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1411
* [FEATURE] Add `aurora_stat_get_db_commit_latency` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1413
* [FEATURE] Add `aurora_stat_dml_activity` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1412
* [FEATURE] Add `aurora_stat_bgwriter` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1426
* [FEATURE] Add `aurora_stat_optimized_reads_cache` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1427
* [FEATURE] Add `aurora_instance` collector for Amazon Aurora PostgreSQL by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1433
* [ENHANCEMENT] Allow running without a configuration file: an empty `--config.file` disables auth modules and avoids misleading startup warnings in single-target mode, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1370
* [ENHANCEMENT] Update `github.com/lib/pq` to v1.12.3, which adds support for `sslmode=prefer`, `sslmode=allow` and `target_session_attrs`, by @RajeshRajendiran in https://github.com/prometheus-community/postgres_exporter/pull/1349
* [ENHANCEMENT] Include the `LICENSE` and `NOTICE` files in the container image by @locker95 in https://github.com/prometheus-community/postgres_exporter/pull/1380
* [BUGFIX] Add unit-correct `pg_database_wraparound_age_datfrozenxid` and `pg_database_wraparound_age_datminmxid` gauges, by @je4yfc in https://github.com/prometheus-community/postgres_exporter/pull/1417. The existing `_seconds` metrics remain as deprecated aliases with unchanged ID-count values; migrate dashboards, rules, and alerts to the new names.
* [BUGFIX] Fix `long_running_transactions` to count only transactions older than a configurable threshold, by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1379, based on the contribution by @moreinhardt in https://github.com/prometheus-community/postgres_exporter/pull/1210
* [BUGFIX] Fix the `wal` collector failing on every scrape on Amazon Aurora PostgreSQL versions that don't support `pg_ls_waldir()` by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1312
* [BUGFIX] Fix the `replication` collector failing on every scrape on Amazon Aurora PostgreSQL, where it now reports only `pg_replication_is_replica`, by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1424, based on the contribution by @dannotripp in https://github.com/prometheus-community/postgres_exporter/pull/1274
* [BUGFIX] Fix key=value DSNs that contain `=` in a value: such a password is now redacted in logs, and `options='-c statement_timeout=5000'` now works for auto-discovered databases and `/probe` targets by @abd-ulbasit in https://github.com/prometheus-community/postgres_exporter/pull/1423
* [BUGFIX] Redact passwords from logged connection errors: errors from the URL parser and the `lib/pq` driver quote the connection string and were logged as is, by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1409
* [BUGFIX] Redact secrets passed as query string parameters, such as `?password=...`, in logged DSNs by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1389
* [BUGFIX] Apply `--collection-timeout` to the legacy exporter, including custom queries from `--extend.query-path`, so that slow queries no longer pile up across scrapes, by @maltere in https://github.com/prometheus-community/postgres_exporter/pull/1393
* [BUGFIX] `stat_activity_autovacuum`: skip autovacuum workers whose `xact_start` is NULL instead of failing the whole collector, by @locker95 in https://github.com/prometheus-community/postgres_exporter/pull/1381
* [BUGFIX] `stat_database`: report errors raised while reading query results instead of ignoring them, by @chieflibrarian in https://github.com/prometheus-community/postgres_exporter/pull/1399

## 0.20.1 / 2026-07-07

* [BUGFIX] stat_replication: fix "slot_name does not exist" by joining `pg_replication_slots` by @megative in https://github.com/prometheus-community/postgres_exporter/pull/1313

## 0.20.0 / 2026-06-29

BREAKING CHANGES:

### Collector flag changes

The `replication_slot` collector has been renamed to `replication_slots`.
Users explicitly enabling or disabling this collector must update their flags:
* `--collector.replication_slot` -> `--collector.replication_slots`
* `--no-collector.replication_slot` -> `--no-collector.replication_slots`
The `--disable-settings-metrics` flag and
`PG_EXPORTER_DISABLE_SETTINGS_METRICS` environment variable have been removed.
Use `--no-collector.settings` instead.

### Metric name changes

The metrics previously exposed by the `replication_slot` collector have been
renamed to use the `pg_replication_slots_` prefix. Update alerts, recording
rules, and dashboards that reference these metrics:
* `pg_replication_slot_slot_current_wal_lsn` -> `pg_replication_slots_slot_current_wal_lsn`
* `pg_replication_slot_slot_confirmed_flush_lsn` -> `pg_replication_slots_slot_confirmed_flush_lsn`
* `pg_replication_slot_slot_is_active` -> `pg_replication_slots_slot_is_active`
* `pg_replication_slot_safe_wal_size_bytes` -> `pg_replication_slots_safe_wal_size_bytes`
* `pg_replication_slot_wal_status` -> `pg_replication_slots_wal_status`

### Standalone collector behavior

The `settings`, `stat_activity`, `stat_archiver`, `stat_replication`, and
`replication_slots` metrics now come from standalone collectors instead of the
legacy default metric map.
These metrics no longer honor `--metric-prefix`, no longer include deprecated
`constantLabels`, and are no longer disabled by `--disable-default-metrics`.
To stop collecting them, disable the corresponding collector explicitly with
its `--no-collector.*` flag.

* [CHANGE] Move `pg_settings` metrics to the standalone `settings` collector by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1303
* [CHANGE] Move `stat_archiver` metrics to a standalone collector by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1304
* [CHANGE] Move `stat_activity` metrics to a standalone collector by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1305
* [CHANGE] Move `stat_replication` metrics to a standalone collector by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1306
* [CHANGE] Rename `replication_slot` to `replication_slots` and move replication slot metrics to a standalone collector by @ArthurSens in https://github.com/prometheus-community/postgres_exporter/pull/1307
* [ENHANCEMENT] Publish container images to GHCR and update PromCI release automation by @roidelapluie in https://github.com/prometheus-community/postgres_exporter/pull/1322
* [BUGFIX] Fix duplicate `pg_stat_progress_vacuum` metrics for cross-database vacuums by @steinbrueckri in https://github.com/prometheus-community/postgres_exporter/pull/1262
* [BUGFIX] Fix `pg_settings` collection when `short_desc` is NULL by @jun-gradial in https://github.com/prometheus-community/postgres_exporter/pull/1327

## 0.19.1 / 2026-02-25

* [CHANGE] Filter and warn about duplicates in pg_stat_statements (#998) by @Nudin in https://github.com/prometheus-community/postgres_exporter/pull/1259
* [ENHANCEMENT] perf/reliability: Optimize pg_stat_statements queries that uses too many temp files by @eugercek in https://github.com/prometheus-community/postgres_exporter/pull/1267
* [BUGFIX] fix: ignore setting `google_dataplex.max_messages` by @cristiangreco in https://github.com/prometheus-community/postgres_exporter/pull/1261
* [BUGFIX] wal: Fix collector NULL SUM(size) by @dannotripp in https://github.com/prometheus-community/postgres_exporter/pull/1265

## 0.19.0 / 2026-02-03

* [CHANGE] Reorganize code to remove the main package by @cristiangreco in https://github.com/prometheus-community/postgres_exporter/pull/1238
* [FEATURE] Allow setting `limit` in `pg_stat_statements` collector by @cristiangreco in https://github.com/prometheus-community/postgres_exporter/pull/1205
* [FEATURE] Allow excluding databases or users names in `stat_statements` collector by @cristiangreco in https://github.com/prometheus-community/postgres_exporter/pull/1232
* [ENHANCEMENT] Enable pprof endpoints for profiling by @SuperQ in https://github.com/prometheus-community/postgres_exporter/pull/1212
* [ENHANCEMENT] Document `stat_checkpointer` collector option by @fabiorueda in https://github.com/prometheus-community/postgres_exporter/pull/1226
* [ENHANCEMENT] Ensure collection of stats succeed in a maximum duration to avoid exhausting PG connections by @pierresouchay in https://github.com/prometheus-community/postgres_exporter/pull/1229
* [BUGFIX] Fix NULL handling on `long_running_transactions` collector by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1230
* [BUGFIX] Do not crash on bad `pg_settings` value by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1252

## 0.18.1 / 2025-09-29

* [BUGFIX] Fix swapped `flushedLsn` and `receiveStartTli` for `wal_receiver` collector by @spantaleev in https://github.com/prometheus-community/postgres_exporter/pull/1198
* [BUGFIX] Fix superfluous semicolon breaking query in `process_idle` by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1197 and https://github.com/prometheus-community/postgres_exporter/pull/1201

## 0.18.0 / 2025-09-25

* [FEATURE] Add `stat_progress_vacuum` collector by @ianbibby in https://github.com/prometheus-community/postgres_exporter/pull/1141
* [FEATURE] Add `buffercache_summary` collector by @sfc-gh-pnuttall in https://github.com/prometheus-community/postgres_exporter/pull/1165
* [FEATURE] `stat_statements`: export query itself together with `queryId` by @Delorien84 in https://github.com/prometheus-community/postgres_exporter/pull/940
* [ENHANCEMENT] Improve error handling for `Server.Scrape` by @BoweFlex in https://github.com/prometheus-community/postgres_exporter/pull/1158
* [ENHANCEMENT] `stat_user_tables`: record table-only size bytes in addition to the total size bytes by @Sticksman Sticksman in https://github.com/prometheus-community/postgres_exporter/pull/1149
* [ENHANCEMENT] (chore) Fix a typo and use `slices.Contains` by @cristiangreco in https://github.com/prometheus-community/postgres_exporter/pull/1176
* [ENHANCEMENT] Update mixin to latest changes from `grafana/postgres_exporter` by @cristiangreco, @gaantunes, @v-zhuravlev and @mshahzeb in https://github.com/prometheus-community/postgres_exporter/pull/1179
* [ENHANCEMENT] Exclude the metrics fetching session's data from pg_stat_activity by @kmoppel in https://github.com/prometheus-community/postgres_exporter/pull/1185
* [BUGFIX] Ensure database connections are always closed by @cristiangreco and @dehaansa in https://github.com/prometheus-community/postgres_exporter/pull/1177
* [BUGFIX] Fix superfluous semicolon breaking query in `process_idle` by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1197

## 0.17.1 / 2025-02-26

* [BUGFIX] Fix: Handle incoming labels with invalid UTF-8 #1131

## 0.17.0 / 2025-02-16

## What's Changed
* [ENHANCEMENT] Add Postgres 17 for CI test by @khiemdoan in https://github.com/prometheus-community/postgres_exporter/pull/1105
* [ENHANCEMENT] Add wait/backend to pg_stat_activity by @fgalind1 in https://github.com/prometheus-community/postgres_exporter/pull/1106
* [ENHANCEMENT] Export last replay age in replication collector by @bitfehler in https://github.com/prometheus-community/postgres_exporter/pull/1085
* [BUGFIX] Fix pg_long_running_transactions time by @jyothikirant-sayukth in https://github.com/prometheus-community/postgres_exporter/pull/1092
* [BUGFIX] Fix to replace dashes with underscore in the metric names by @aagarwalla-fx in https://github.com/prometheus-community/postgres_exporter/pull/1103
* [BIGFIX] Checkpoint related columns in PG 17 have been moved from pg_stat_bgwriter to pg_stat_checkpointer by @n-rodriguez in https://github.com/prometheus-community/postgres_exporter/pull/1072
* [BUGFIX] Fix pg_stat_statements for PG17 by @NevermindZ4 in https://github.com/prometheus-community/postgres_exporter/pull/1114
* [BUGFIX] Handle pg_replication_slots on pg<13 by @michael-todorovic in https://github.com/prometheus-community/postgres_exporter/pull/1098
* [BUGFIX] Fix missing dsn sanitization for logging by @sysadmind in https://github.com/prometheus-community/postgres_exporter/pull/1104

## New Contributors
* @jyothikirant-sayukth made their first contribution in https://github.com/prometheus-community/postgres_exporter/pull/1092
* @aagarwalla-fx made their first contribution in https://github.com/prometheus-community/postgres_exporter/pull/1103
* @NevermindZ4 made their first contribution in https://github.com/prometheus-community/postgres_exporter/pull/1114
* @michael-todorovic made their first contribution in https://github.com/prometheus-community/postgres_exporter/pull/1098
* @fgalind1 made their first contribution in https://github.com/prometheus-community/postgres_exporter/pull/1106

**Full Changelog**: https://github.com/prometheus-community/postgres_exporter/compare/v0.16.0...v0.17.0

## 0.16.0 / 2024-11-10

BREAKING CHANGES:

The logging system has been replaced with log/slog from the stdlib. This change is being made across the prometheus ecosystem. The logging output has changed, but the messages and levels remain the same. The `ts` label for the timestamp has bewen replaced with `time`, the accuracy is less, and the timezone is not forced to UTC. The `caller` field has been replaced by the `source` field, which now includes the full path to the source file. The `level` field now exposes the log level in capital letters.

* [CHANGE] Replace logging system #1073
* [ENHANCEMENT] Add save_wal_size and wal_status to replication_slot collector #1027
* [ENHANCEMENT] Add roles collector and connection limit metrics to database collector #997
* [ENHANCEMENT] Excluded databases log messgae is now info level #1003
* [ENHANCEMENT] Add active_time to stat_database collector #961
* [ENHANCEMENT] Add slot_type label to replication_slot collector #960
* [BUGFIX] Fix walreceiver collectore when no repmgr #1086
* [BUGFIX] Remove logging errors on replicas #1048
* [BUGFIX] Fix active_time query on postgres>=14 #1045

## 0.15.0 / 2023-10-27

* [ENHANCEMENT] Add 1kB and 2kB units #915
* [BUGFIX] Add error log when probe collector creation fails #918
* [BUGFIX] Fix test build failures on 32-bit arch #919
* [BUGFIX] Adjust collector to use separate connection per scrape #936

## 0.14.0 / 2023-09-11

* [CHANGE] Add `state` label to pg_process_idle_seconds #862
* [CHANGE] Change database connections to one per scrape #882 #902
* [ENHANCEMENT] Add wal collector #858
* [ENHANCEMENT] Add database_wraparound collector #834
* [ENHANCEMENT] Add stat_activity_autovacuum collector #840
* [ENHANCEMENT] Add stat_wal_receiver collector #844
* [ENHANCEMENT] Add xlog_location collector #849
* [ENHANCEMENT] Add statio_user_indexes collector #845
* [ENHANCEMENT] Add long_running_transactions collector #836
* [ENHANCEMENT] Add pg_stat_user_tables_size_bytes metric #904
* [BUGFIX] Fix tests on 32-bit systems #857
* [BUGFIX] Fix pg_stat_statements metrics on Postgres 13+ #874 #876
* [BUGFIX] Fix pg_stat_database metrics for NULL stats_reset #877
* [BUGFIX] Fix pg_replication_lag_seconds on Postgres 10+ when master is idle #895

## 0.13.2 / 2023-07-21

* [BUGFIX] Fix type issues on pg_postmaster metrics #828
* [BUGFIX] Fix pg_replication collector instantiation #854
* [BUGFIX] Fix pg_process_idle metrics #855

## 0.13.1 / 2023-06-27

* [BUGFIX] Make collectors not fail on null values #823

## 0.13.0 / 2023-06-21

BREAKING CHANGES:

Please note, the following features are deprecated and may be removed in a future release:
- `auto-discover-databases`
- `extend.query-path`
- `constantLabels`
- `exclude-databases`
- `include-databases`

This exporter is meant to monitor PostgresSQL servers, not the user data/databases. If
you need a generic SQL report exporter https://github.com/burningalchemist/sql_exporter
is recommended.

* [CHANGE] Adjust log level for collector startup #784
* [CHANGE] Move queries from queries.yaml to collectors #801
* [CHANGE] Deprecate extend queries feature #811
* [CHANGE] Deprecate additional database features #815
* [CHANGE] Convert pg_stat_database to new collector #685
* [ENHANCEMENT] Supports alternate postgres:// prefix in URLs #787
* [BUGFIX] Fix pg_setting different help values #771
* [BUGFIX] Fix column type for pg_replication_slots #777
* [BUGFIX] Fix pg_stat_database collector #809

## 0.12.1 / 2023-06-12
* [BUGFIX] Fix column type for pg_replication_slots #777

## 0.12.0 / 2023-03-21

BREAKING CHANGES:

This release changes support for multiple postgres servers to use the
multi-target exporter pattern. This makes it much easier to monitor multiple
PostgreSQL servers from a single exporter by passing the target via URL
params. See the Multi-Target Support section of the README.

* [CHANGE] Add multi-target support #618
* [CHANGE] Add usename and application_name to pg_stat_activity metrics #673
* [FEATURE] Add replication metrics from pg_replication_slots #747
* [BUGFIX] Add dsn type for handling datasources #678
* [BUGFIX] Add 64kB unit for postgres 15 #740
* [BUGFIX] Add 4kB unit for postgres compiled with small blocks #699

## 0.11.1 / 2022-08-01

* [BUGFIX] Fix checkpoint_write_time value type #666
* [BUGFIX] Fix checkpoint_sync_time value type #667

## 0.11.0 / 2022-07-28

NOTE: pg_stat_bgwriter counter metrics had the `_total` suffix added #556

* [CHANGE] refactor pg_stat_bgwriter metrics into standalone collector #556
* [FEATURE] Add pg_database collector #613
* [ENHANCEMENT] Add pg_database_size_bytes metric #613
* [BUGFIX] Avoid parsing error from bogus Azure Flexible Server custom GUC #587
* [BUGFIX] Fix pg_stat_archiver error in 9.4 and earlier. #599
* [BUGFIX] Sanitize setting values because of Aurora irregularity #620

## 0.10.1 / 2022-01-14

* [BUGFIX] Fix broken log-level for values other than debug. #560

## 0.10.0 / 2021-07-08

* [ENHANCEMENT] Add ability to set included databases when autoDiscoverDatabases is enabled #499
* [BUGFIX] fix pg_replication_slots on postgresql versions 9.4 <> 10.0 #537

## 0.9.0 / 2021-03-01

First release under the Prometheus Community organisation.

* [CHANGE] Update build to use standard Prometheus promu/Dockerfile
* [ENHANCEMENT] Remove duplicate column in queries.yml #433
* [ENHANCEMENT] Add query for 'pg_replication_slots' #465
* [ENHANCEMENT] Allow a custom prefix for metric namespace #387
* [ENHANCEMENT] Improve PostgreSQL replication lag detection #395
* [ENHANCEMENT] Support connstring syntax when discovering databases #473
* [ENHANCEMENT] Detect SIReadLock locks in the pg_locks metric #421
* [BUGFIX] Fix pg_database_size_bytes metric in queries.yaml #357
* [BUGFIX] Don't ignore errors in parseUserQueries #362
* [BUGFIX] Fix queries.yaml for AWS RDS #370
* [BUGFIX] Recover when connection cannot be established at startup #415
* [BUGFIX] Don't retry if an error occurs #426
* [BUGFIX] Do not panic on incorrect env #457

## 0.8.0 / 2019-11-25

* Add a build info metric (#323)
* Re-add pg_stat_bgwriter metrics which were accidentally removed in the previous version. (resolves #336)
* Export pg_stat_archiver metrics (#324)
* Add support for 'DATA_SOURCE_URI_FILE' envvar.
* Resolve #329
* Added new field "master" to queries.yaml. (credit to @sfalkon)
  - If "master" is true, query will be call only on once database in instance
* Change queries.yaml for work with autoDiscoveryDatabases options (credit to @sfalkon)
  - added current database name to metrics because any database in cluster maybe have the same table names
  - added "master" field for query instance metrics.

## 0.7.0 / 2019-11-01

Introduces some more significant changes, hence the minor version bump in
such a short time frame.

* Rename pg_database_size to pg_database_size_bytes in queries.yml.
* Add pg_stat_statements to sample queries.yml file.
* Add support for optional namespace caching. (#319)
* Fix some autodiscovery problems (#314) (resolves #308)
* Yaml parsing refactor (#299)
* Don't stop generating fingerprint while encountering value with "=" sign (#318)
  (may resolve problems with passwords and special characters).

## 0.6.0 / 2019-10-30

* Add SQL for grant connect (#303)
* Expose pg_current_wal_lsn_bytes (#307)
* [minor] fix landing page content-type (#305)
* Updated lib/pg driver to 1.2.0 in order to support stronger SCRAM-SHA-256 authentication. This drops support for Go < 1.11 and PostgreSQL < 9.4. (#304)
* Provide more helpful default values for tables that have never been vacuumed (#310)
* Add retries to getServer() (#316)
* Fix pg_up metric returns last calculated value without explicit resetting (#291)
* Discover only databases that are not templates and allow connections (#297)
* Add --exclude-databases option (#298)

## 0.5.1 / 2019-07-09

* Add application_name as a label for pg_stat_replication metrics (#285).

## 0.5.0 / 2019-07-03

It's been far too long since I've done a release and we have a lot of accumulated changes.

* Docker image now runs as a non-root user named "postgres_exporter"
* Add `--auto-discover-databases` option, which automatically discovers and scrapes all databases.
* Add support for boolean data types as metrics
* Replication lag is now expressed as a float and not truncated to an integer.
* When default metrics are disabled, no version metrics are collected anymore either.
* BUGFIX: Fix exporter panic when postgres server goes down.
* Add support for collecting metrics from multiple servers.
* PostgreSQL 11 is now supported in the integration tests.

## 0.4.7 / 2018-10-02

* Added a query for v9.1 pg_stat_activity.
* Add `--constantLabels` flag to allow applying fixed constant labels to metrics.
* queries.yml: dd pg_statio_user_tables.
* Support 'B' suffix in units.

## 0.4.6 / 2018-04-15

* Fix issue #173 - 32 and 64mb unit sizes were not supported in pg_settings.

## 0.4.5 / 2018-02-27

* Add commandline flag to disable default metrics (thanks @hsun-cnnxty)

## 0.4.4 / 2018-03-21

* Bugfix for 0.4.3 which broke pg_up (it would always be 0).
* pg_up is now refreshed based on database Ping() every scrape.
* Re-release of 0.4.4 to fix version numbering.

## 0.4.2 / 2018-02-19

* Adds the following environment variables for overriding defaults:
    * `PG_EXPORTER_WEB_LISTEN_ADDRESS`
    * `PG_EXPORTER_WEB_TELEMETRY_PATH`
    * `PG_EXPORTER_EXTEND_QUERY_PATH`

* Add Content-Type to HTTP landing page.
* Fix Makefile to produce .exe binaries for Windows.

## 0.4.1 / 2017-11-30

* No code changes to v0.4.0 for the exporter.
* First release switching to tar-file based distribution.
* First release with Windows and Darwin cross-builds.\\

## 0.4.0 / 2017-11-29

* Fix panic due to inconsistent label cardinality when using queries.yaml with
  queries which return extra columns.
* Add metric for whether the user queries YAML file parsed correctly. This also
  includes the filename and SHA256 sum allowing tracking of updates.
* Add pg_up metric to indicate whether the exporter was able to connect and
  Ping() the PG instance before a scrape.
* Fix broken link in landing page for `/metrics`

## 0.3.0 / 2017-10-23

* Add support for PostgreSQL 10.

## 0.2.3 / 2017-09-07

* Add support for the 16kB unit when decoding pg_settings. (#101)

## 0.2.2 / 2017-08-04

* Fix DSN logging. The exporter previously never actually logged the DSN when
  database connections failed. This was also masking a logic error which could
  potentially lead to a crash when DSN was unparseable, though no actual
  crash could be produced in testing.

## 0.2.1 / 2017-06-07

* Ignore functions that cannot be executed during replication recovery (#52)
* Add a `-version` flag finally.
* Add confirmed_flush_lsn to pg_stat_replication.

## 0.2.0 / 2017-04-18

* Major change - use pg_settings to retrieve runtime variables. Adds >180
  new metrics and descriptions (big thanks to Matt Bostock for this work).

  Removes the following metrics:
  ```
  pg_runtime_variable_max_connections
  pg_runtime_variable_max_files_per_process
  pg_runtime_variable_max_function_args
  pg_runtime_variable_max_identifier_length
  pg_runtime_variable_max_index_keys
  pg_runtime_variable_max_locks_per_transaction
  pg_runtime_variable_max_pred_locks_per_transaction
  pg_runtime_variable_max_prepared_transactions
  pg_runtime_variable_max_standby_archive_delay_milliseconds
  pg_runtime_variable_max_standby_streaming_delay_milliseconds
  pg_runtime_variable_max_wal_senders
  ```

  They are replaced by equivalent names under `pg_settings` with the exception of
  ```
  pg_runtime_variable_max_standby_archive_delay_milliseconds
  pg_runtime_variable_max_standby_streaming_delay_milliseconds
  ```
  which are replaced with
  ```
  pg_settings_max_standby_archive_delay_seconds
  pg_settings_max_standby_streaming_delay_seconds
  ```

## 0.1.3 / 2017-02-21

* Update the Go build to 1.7.5 to include a fix for NAT handling.
* Fix passwords leaking in DB url error message on connection failure.

## 0.1.2 / 2017-02-07

* Use a connection pool of size 1 to reduce memory churn on target database.

## 0.1.1 / 2016-11-29

* Fix pg_stat_replication metrics not being collected due to semantic version
  filter problem.

## 0.1.0 / 2016-11-21

* Change default port to 9187.
* Fix regressions with pg_stat_replication on older versions of Postgres.
* Add pg_static metric to store version strings as labels.
* Much more thorough testing structure.
* Move to semantic versioning for releases and docker image publications.

## 0.0.1 / 2016-06-03

Initial release for publication.
