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
	"log/slog"

	"github.com/blang/semver/v4"
	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(statSLRUSubsystem, serverScope, NewPGStatSLRUCollector)
}

type PGStatSLRUCollector struct {
	log *slog.Logger
}

func NewPGStatSLRUCollector(config collectorConfig) (Collector, error) {
	return &PGStatSLRUCollector{log: config.logger}, nil
}

var (
	statSLRUBlksZeroedDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "blks_zeroed_total"),
		"Number of blocks zeroed during initializations.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUBlksHitDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "blks_hit_total"),
		"Number of times disk blocks were found already in the SLRU, so that a read was not necessary.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUBlksReadDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "blks_read_total"),
		"Number of disk blocks read for this SLRU.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUBlksWrittenDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "blks_written_total"),
		"Number of disk blocks written for this SLRU.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUBlksExistsDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "blks_exists_total"),
		"Number of blocks checked for existence for this SLRU.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUFlushesDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "flushes_total"),
		"Number of flushes of dirty data for this SLRU.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUTruncatesDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "truncates_total"),
		"Number of truncates for this SLRU.",
		[]string{"name"},
		prometheus.Labels{},
	)
	statSLRUStatsResetDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statSLRUSubsystem, "stats_reset_timestamp_seconds"),
		"Unix timestamp in seconds at which these statistics were last reset.",
		[]string{"name"},
		prometheus.Labels{},
	)

	statSLRUQuery = `SELECT
		name,
		blks_zeroed,
		blks_hit,
		blks_read,
		blks_written,
		blks_exists,
		flushes,
		truncates,
		extract(EPOCH FROM stats_reset) AS stats_reset
	FROM
		pg_stat_slru;`
)

func (c PGStatSLRUCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	if instance.version.LT(semver.MustParse("13.0.0")) {
		if c.log != nil {
			c.log.Debug("stat_slru collector is not available on PostgreSQL < 13.0.0, skipping")
		}
		return nil
	}

	rows, err := instance.getDB().QueryContext(ctx, statSLRUQuery)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var name sql.NullString
		var blksZeroed, blksHit, blksRead, blksWritten, blksExists, flushes, truncates sql.NullInt64
		var statsReset sql.NullFloat64
		if err := rows.Scan(&name, &blksZeroed, &blksHit, &blksRead, &blksWritten, &blksExists, &flushes, &truncates, &statsReset); err != nil {
			return err
		}
		if !name.Valid {
			continue
		}
		for _, counter := range []struct {
			desc  *prometheus.Desc
			value sql.NullInt64
		}{
			{statSLRUBlksZeroedDesc, blksZeroed},
			{statSLRUBlksHitDesc, blksHit},
			{statSLRUBlksReadDesc, blksRead},
			{statSLRUBlksWrittenDesc, blksWritten},
			{statSLRUBlksExistsDesc, blksExists},
			{statSLRUFlushesDesc, flushes},
			{statSLRUTruncatesDesc, truncates},
		} {
			ch <- prometheus.MustNewConstMetric(counter.desc, prometheus.CounterValue, int64CounterValue(counter.value, instance.wrapLargeCounters), name.String)
		}
		if statsReset.Valid {
			ch <- prometheus.MustNewConstMetric(statSLRUStatsResetDesc, prometheus.GaugeValue, statsReset.Float64, name.String)
		}
	}
	return rows.Err()
}
