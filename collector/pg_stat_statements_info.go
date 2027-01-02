// Copyright The Prometheus Authors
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

	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(statStatementsInfoSubsystem, serverScope, NewPGStatStatementsInfoCollector)
}

// PGStatStatementsInfoCollector collects statistics about the
// pg_stat_statements module itself from pg_stat_statements_info. It reports no
// data on servers without the view, see statStatementsInfoExistsQuery.
type PGStatStatementsInfoCollector struct{}

func NewPGStatStatementsInfoCollector(collectorConfig) (Collector, error) {
	return &PGStatStatementsInfoCollector{}, nil
}

var (
	statStatementsInfoDeallocDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsInfoSubsystem, "dealloc_total"),
		"Number of times pg_stat_statements evicted its least-executed entries because more distinct statements than pg_stat_statements.max were observed. Each time can evict many entries.",
		[]string{},
		prometheus.Labels{},
	)
	statStatementsInfoStatsResetTimestampDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statStatementsInfoSubsystem, "stats_reset_timestamp_seconds"),
		"Unix timestamp in seconds at which all statistics in pg_stat_statements were last reset",
		[]string{},
		prometheus.Labels{},
	)

	// The view was added in version 1.9 of the extension, which ships with
	// PostgreSQL 14. The server version is not enough to tell whether it
	// exists: the extension may not be installed, and upgrading the server
	// keeps the old extension version until ALTER EXTENSION ... UPDATE.
	statStatementsInfoExistsQuery = `SELECT to_regclass('pg_stat_statements_info') IS NOT NULL`

	statStatementsInfoQuery = `SELECT
		dealloc,
		extract(EPOCH FROM stats_reset) AS stats_reset
	FROM
		pg_stat_statements_info;`
)

func (PGStatStatementsInfoCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	db := instance.getDB()

	var exists bool
	if err := db.QueryRowContext(ctx, statStatementsInfoExistsQuery).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNoData
	}

	var dealloc sql.NullInt64
	var statsReset sql.NullFloat64
	if err := db.QueryRowContext(ctx, statStatementsInfoQuery).Scan(&dealloc, &statsReset); err != nil {
		return err
	}

	if dealloc.Valid {
		ch <- prometheus.MustNewConstMetric(statStatementsInfoDeallocDesc, prometheus.CounterValue, int64CounterValue(dealloc, instance.wrapLargeCounters))
	}
	if statsReset.Valid {
		ch <- prometheus.MustNewConstMetric(statStatementsInfoStatsResetTimestampDesc, prometheus.GaugeValue, statsReset.Float64)
	}
	return nil
}
