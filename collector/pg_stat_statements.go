// Copyright 2023 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package collector

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"

	"github.com/blang/semver/v4"
	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
)

var defaultStatementLimit = fmt.Sprintf("%d", config.DefaultPGStatStatementsLimit)

func init() {
	// WARNING:
	//   Disabled by default because this set of metrics can be quite expensive on a busy server
	//   Every unique query will cause a new timeseries to be created
	registerCollector(statStatementsSubsystem, serverScope, NewPGStatStatementsCollector)
}

func defaultPGStatStatementsConfig() config.PGStatStatementsConfig {
	return config.PGStatStatementsConfig{
		IncludeBlockMetrics: config.DefaultPGStatStatementsIncludeBlockMetrics,
		IncludeWALMetrics:   config.DefaultPGStatStatementsIncludeWALMetrics,
		IncludeQuery:        config.DefaultPGStatStatementsIncludeQuery,
		QueryLength:         config.DefaultPGStatStatementsQueryLength,
		Limit:               config.DefaultPGStatStatementsLimit,
	}
}

func withPGStatStatementsDefaults(c config.PGStatStatementsConfig) config.PGStatStatementsConfig {
	defaults := defaultPGStatStatementsConfig()
	if c.QueryLength == 0 {
		c.QueryLength = defaults.QueryLength
	}
	if c.Limit == 0 {
		c.Limit = defaults.Limit
	}
	return c
}

type PGStatStatementsCollector struct {
	log                   *slog.Logger
	includeBlockMetrics   bool
	includeWALMetrics     bool
	includeQueryStatement bool
	statementLength       uint
	statementLimit        uint
	excludedDatabases     []string
	excludedUsers         []string
}

func NewPGStatStatementsCollector(collectorCfg collectorConfig) (Collector, error) {
	statStatementsConfig := withPGStatStatementsDefaults(collectorCfg.pgStatStatementsConfig)

	return &PGStatStatementsCollector{
		log:                   collectorCfg.logger,
		includeBlockMetrics:   statStatementsConfig.IncludeBlockMetrics,
		includeWALMetrics:     statStatementsConfig.IncludeWALMetrics,
		includeQueryStatement: statStatementsConfig.IncludeQuery,
		statementLength:       statStatementsConfig.QueryLength,
		statementLimit:        statStatementsConfig.Limit,
		excludedDatabases:     statStatementsConfig.ExcludeDatabases,
		excludedUsers:         statStatementsConfig.ExcludeUsers,
	}, nil
}

var (
	statementPG13 = semver.MustParse("13.0.0")
	statementPG17 = semver.MustParse("17.0.0")

	statStatementsCallsTotal = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "calls_total"),
		"Number of times executed",
		[]string{"user", "datname", "queryid"},
		prometheus.Labels{},
	)
	statStatementsSecondsTotal = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "seconds_total"),
		"Total time spent in the statement, in seconds",
		[]string{"user", "datname", "queryid"},
		prometheus.Labels{},
	)
	statStatementsRowsTotal = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "rows_total"),
		"Total number of rows retrieved or affected by the statement",
		[]string{"user", "datname", "queryid"},
		prometheus.Labels{},
	)
	statStatementsBlockReadSecondsTotal = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "block_read_seconds_total"),
		"Total time the statement spent reading blocks, in seconds",
		[]string{"user", "datname", "queryid"},
		prometheus.Labels{},
	)
	statStatementsBlockWriteSecondsTotal = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "block_write_seconds_total"),
		"Total time the statement spent writing blocks, in seconds",
		[]string{"user", "datname", "queryid"},
		prometheus.Labels{},
	)

	statStatementsQuery = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, "query_id"),
		"SQL Query to queryid mapping",
		[]string{"queryid", "query"},
		prometheus.Labels{},
	)
)

type statementCounter struct {
	column string
	desc   *prometheus.Desc
}

func newStatementCounter(column, help string) statementCounter {
	return statementCounter{column, prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsSubsystem, column+"_total"),
		help, []string{"user", "datname", "queryid"}, nil,
	)}
}

var statementBlockCounters = []statementCounter{
	newStatementCounter("shared_blks_hit", "Total number of shared blocks found in cache by the statement"),
	newStatementCounter("shared_blks_read", "Total number of shared blocks read by the statement"),
	newStatementCounter("shared_blks_dirtied", "Total number of shared blocks dirtied by the statement"),
	newStatementCounter("shared_blks_written", "Total number of shared blocks written by the statement"),
	newStatementCounter("local_blks_hit", "Total number of local blocks found in cache by the statement"),
	newStatementCounter("local_blks_read", "Total number of local blocks read by the statement"),
	newStatementCounter("local_blks_dirtied", "Total number of local blocks dirtied by the statement"),
	newStatementCounter("local_blks_written", "Total number of local blocks written by the statement"),
	newStatementCounter("temp_blks_read", "Total number of temporary blocks read by the statement"),
	newStatementCounter("temp_blks_written", "Total number of temporary blocks written by the statement"),
}

var statementWALCounters = []statementCounter{
	newStatementCounter("wal_records", "Total number of WAL records generated by the statement"),
	newStatementCounter("wal_fpi", "Total number of WAL full-page images generated by the statement"),
}

var statementWALBytes = newStatementCounter("wal_bytes", "Total amount of WAL generated by the statement, in bytes")

const (
	pgStatStatementQuerySelect      = `LEFT(pg_stat_statements.query, %d) as query,`
	pgStatStatementExcludeDatabases = `AND pg_database.datname NOT IN (%s) `
	pgStatStatementExcludeUsers     = `AND pg_get_userbyid(userid) NOT IN (%s) `

	pgStatStatementsQuery = `SELECT
		pg_get_userbyid(userid) as user,
		pg_database.datname,
		pg_stat_statements.queryid,
		%s
		pg_stat_statements.calls as calls_total,
		pg_stat_statements.total_time / 1000.0 as seconds_total,
		pg_stat_statements.rows as rows_total,
		pg_stat_statements.blk_read_time / 1000.0 as block_read_seconds_total,
		pg_stat_statements.blk_write_time / 1000.0 as block_write_seconds_total
		FROM pg_stat_statements
	JOIN pg_database
		ON pg_database.oid = pg_stat_statements.dbid
	WHERE
		total_time > (
		SELECT percentile_cont(0.1)
			WITHIN GROUP (ORDER BY total_time)
			FROM pg_stat_statements
		)
		%s %s
	ORDER BY seconds_total DESC
	LIMIT %s;`

	// Since PostgreSQL 14 a statement has separate top-level and nested entries
	// (the toplevel column) with the same user, database and queryid. Those three
	// are the metric labels, so this query and the PG17 one sum the entries.
	// Only the cut text is aggregated: full texts would inflate temporary files.
	pgStatStatementsQuery_PG13 = `SELECT
		pg_get_userbyid(userid) as user,
		pg_database.datname,
		pg_stat_statements.queryid,
		%s
		pg_stat_statements.calls as calls_total,
		pg_stat_statements.total_exec_time / 1000.0 as seconds_total,
		pg_stat_statements.rows as rows_total,
		pg_stat_statements.blk_read_time / 1000.0 as block_read_seconds_total,
		pg_stat_statements.blk_write_time / 1000.0 as block_write_seconds_total
		FROM (
		SELECT userid, dbid, queryid, MIN(LEFT(query, %d)) AS query,%s
			SUM(calls)::bigint AS calls, SUM(total_exec_time) AS total_exec_time, SUM(rows)::bigint AS rows,
			SUM(blk_read_time) AS blk_read_time, SUM(blk_write_time) AS blk_write_time
			FROM pg_stat_statements(%t)
			GROUP BY userid, dbid, queryid
		) AS pg_stat_statements
	JOIN pg_database
		ON pg_database.oid = pg_stat_statements.dbid
	WHERE
		total_exec_time > (
		SELECT percentile_cont(0.1)
			WITHIN GROUP (ORDER BY total_exec_time)
			FROM pg_stat_statements(false)
		)
		%s %s
	ORDER BY seconds_total DESC
	LIMIT %s;`

	pgStatStatementsQuery_PG17 = `SELECT
		pg_get_userbyid(userid) as user,
		pg_database.datname,
		pg_stat_statements.queryid,
		%s
		pg_stat_statements.calls as calls_total,
		pg_stat_statements.total_exec_time / 1000.0 as seconds_total,
		pg_stat_statements.rows as rows_total,
		pg_stat_statements.shared_blk_read_time / 1000.0 as block_read_seconds_total,
		pg_stat_statements.shared_blk_write_time / 1000.0 as block_write_seconds_total
		FROM (
		SELECT userid, dbid, queryid, MIN(LEFT(query, %d)) AS query,%s
			SUM(calls)::bigint AS calls, SUM(total_exec_time) AS total_exec_time, SUM(rows)::bigint AS rows,
			SUM(shared_blk_read_time) AS shared_blk_read_time, SUM(shared_blk_write_time) AS shared_blk_write_time
			FROM pg_stat_statements(%t)
			GROUP BY userid, dbid, queryid
		) AS pg_stat_statements
	JOIN pg_database
		ON pg_database.oid = pg_stat_statements.dbid
	WHERE
		total_exec_time > (
		SELECT percentile_cont(0.1)
			WITHIN GROUP (ORDER BY total_exec_time)
			FROM pg_stat_statements(false)
		)
		%s %s
	ORDER BY seconds_total DESC
	LIMIT %s;`
)

func (c PGStatStatementsCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	var projection strings.Builder
	if c.includeQueryStatement {
		fmt.Fprintf(&projection, pgStatStatementQuerySelect, c.statementLength)
	}
	var counters []statementCounter
	if c.includeBlockMetrics {
		counters = append(counters, statementBlockCounters...)
	}
	includeWAL := c.includeWALMetrics && instance.version.GE(statementPG13)
	if includeWAL {
		counters = append(counters, statementWALCounters...)
	}
	var aggregates strings.Builder
	for _, counter := range counters {
		if instance.version.GE(statementPG13) {
			fmt.Fprintf(&aggregates, " SUM(%[1]s)::bigint AS %[1]s,", counter.column)
		}
		fmt.Fprintf(&projection, "pg_stat_statements.%s, ", counter.column)
	}
	// wal_bytes is numeric and may exceed the signed bigint range.
	if includeWAL {
		fmt.Fprintf(&aggregates, " SUM(%[1]s) AS %[1]s,", statementWALBytes.column)
		fmt.Fprintf(&projection, "pg_stat_statements.%s, ", statementWALBytes.column)
	}
	querySelect := projection.String()
	databaseFilter := c.buildExclusionClause(c.excludedDatabases, pgStatStatementExcludeDatabases)
	userFilter := c.buildExclusionClause(c.excludedUsers, pgStatStatementExcludeUsers)
	statementLimit := defaultStatementLimit
	if c.statementLimit > 0 {
		statementLimit = fmt.Sprintf("%d", c.statementLimit)
	}

	var query string
	switch {
	case instance.version.GE(statementPG17):
		query = fmt.Sprintf(pgStatStatementsQuery_PG17, querySelect, c.statementLength, aggregates.String(), c.includeQueryStatement, databaseFilter, userFilter, statementLimit)
	case instance.version.GE(statementPG13):
		query = fmt.Sprintf(pgStatStatementsQuery_PG13, querySelect, c.statementLength, aggregates.String(), c.includeQueryStatement, databaseFilter, userFilter, statementLimit)
	default:
		query = fmt.Sprintf(pgStatStatementsQuery, querySelect, databaseFilter, userFilter, statementLimit)
	}

	db := instance.getDB()
	rows, err := db.QueryContext(ctx, query)

	if err != nil {
		return err
	}
	defer rows.Close()
	// Buffer row data until iteration succeeds, without retaining metric objects.
	type statementRow struct {
		user, database, id                string
		query                             sql.NullString
		calls, seconds, rows, read, write float64
		optional                          []float64
		walBytes                          float64
	}
	var results []statementRow
	presentQueryIds := make(map[string]struct{})
	seen := make(map[string]struct{}) // to track duplicates by (user, datname, queryid)

	var user, datname, queryid, statement sql.NullString
	var callsTotal, rowsTotal sql.NullInt64
	var secondsTotal, blockReadSecondsTotal, blockWriteSecondsTotal sql.NullFloat64
	columns := []any{&user, &datname, &queryid}
	if c.includeQueryStatement {
		columns = append(columns, &statement)
	}
	values := make([]sql.NullInt64, len(counters))
	for i := range values {
		columns = append(columns, &values[i])
	}
	var walBytes sql.NullFloat64
	if includeWAL {
		columns = append(columns, &walBytes)
	}
	columns = append(columns, &callsTotal, &secondsTotal, &rowsTotal, &blockReadSecondsTotal, &blockWriteSecondsTotal)
	for rows.Next() {
		if err := rows.Scan(columns...); err != nil {
			return err
		}

		userLabel := "unknown"
		if user.Valid {
			userLabel = user.String
		}
		datnameLabel := "unknown"
		if datname.Valid {
			datnameLabel = datname.String
		}
		queryidLabel := "unknown"
		if queryid.Valid {
			queryidLabel = queryid.String
		}

		key := fmt.Sprintf("%s|%s|%s", userLabel, datnameLabel, queryidLabel)
		_, ok := seen[key]
		if ok {
			c.log.Warn("Duplicate found", "user", userLabel, "datname", datnameLabel, "queryid", queryidLabel)
			continue
		}
		seen[key] = struct{}{}

		result := statementRow{
			user: userLabel, database: datnameLabel, id: queryidLabel, query: statement,
			calls:    int64CounterValue(callsTotal, instance.wrapLargeCounters),
			seconds:  nullFloat64Value(secondsTotal),
			rows:     int64CounterValue(rowsTotal, instance.wrapLargeCounters),
			read:     nullFloat64Value(blockReadSecondsTotal),
			write:    nullFloat64Value(blockWriteSecondsTotal),
			optional: make([]float64, len(values)),
		}
		for i, value := range values {
			result.optional[i] = int64CounterValue(value, instance.wrapLargeCounters)
		}
		if includeWAL {
			result.walBytes = nullFloat64Value(walBytes)
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, result := range results {
		emit := func(desc *prometheus.Desc, value float64) {
			ch <- prometheus.MustNewConstMetric(desc, prometheus.CounterValue, value, result.user, result.database, result.id)
		}
		emit(statStatementsCallsTotal, result.calls)
		emit(statStatementsSecondsTotal, result.seconds)
		emit(statStatementsRowsTotal, result.rows)
		emit(statStatementsBlockReadSecondsTotal, result.read)
		emit(statStatementsBlockWriteSecondsTotal, result.write)
		for i, counter := range counters {
			emit(counter.desc, result.optional[i])
		}
		if includeWAL {
			emit(statementWALBytes.desc, result.walBytes)
		}
		if c.includeQueryStatement {
			if _, ok := presentQueryIds[result.id]; !ok {
				presentQueryIds[result.id] = struct{}{}
				queryLabel := "unknown"
				if result.query.Valid {
					queryLabel = result.query.String
				}
				ch <- prometheus.MustNewConstMetric(statStatementsQuery, prometheus.CounterValue, 1, result.id, queryLabel)
			}
		}
	}
	return nil
}

func (c PGStatStatementsCollector) buildExclusionClause(identifiers []string, clauseTemplate string) string {
	if len(identifiers) == 0 {
		return ""
	}

	escaped := make([]string, 0, len(identifiers))
	for _, identifier := range identifiers {
		escaped = append(escaped, fmt.Sprintf("'%s'", strings.ReplaceAll(identifier, "'", "''")))
	}

	return fmt.Sprintf(clauseTemplate, strings.Join(escaped, ", "))
}
