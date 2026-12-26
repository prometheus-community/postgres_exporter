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

	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(walSubsystem, serverScope, NewPGWALCollector)
}

type PGWALCollector struct {
}

func NewPGWALCollector(config collectorConfig) (Collector, error) {
	return &PGWALCollector{}, nil
}

var (
	pgWALSegments = prometheus.NewDesc(
		prometheus.BuildFQName(
			namespace,
			walSubsystem,
			"segments",
		),
		"Number of WAL segments",
		[]string{}, nil,
	)
	pgWALSize = prometheus.NewDesc(
		prometheus.BuildFQName(
			namespace,
			walSubsystem,
			"size_bytes",
		),
		"Total size of WAL segments",
		[]string{}, nil,
	)

	pgWALCurrentLSN = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, walSubsystem, "current_lsn_bytes"),
		"Current WAL position in bytes from 0/0",
		nil, nil,
	)

	// Aurora readers reject pg_last_wal_receive_lsn(). Leave their position
	// NULL so the directory metrics remain available.
	pgWALQuery = `
		SELECT
			COUNT(*) AS segments,
			SUM(size) AS size,
			pg_wal_lsn_diff(
				CASE
					WHEN NOT pg_is_in_recovery() THEN pg_current_wal_lsn()
					WHEN NOT $1 THEN COALESCE(pg_last_wal_receive_lsn(), pg_last_wal_replay_lsn())
				END, '0/0'
			)::float8 AS current_lsn_bytes
		FROM pg_ls_waldir()
		WHERE name ~ '^[0-9A-F]{24}$'`
)

func (c PGWALCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	if instance.version.Major < 10 {
		return ErrNoData
	}
	row := instance.getDB().QueryRowContext(ctx, pgWALQuery, instance.isAurora)

	var segments uint64
	var size sql.NullInt64
	var currentLSN sql.NullFloat64
	err := row.Scan(&segments, &size, &currentLSN)
	if err != nil {
		// Some Amazon Aurora PostgreSQL versions reject pg_ls_waldir() as
		// feature_not_supported. Report no data there instead of failing
		// every scrape; other Aurora versions run it as usual.
		if instance.isAurora && isFeatureNotSupported(err) {
			return ErrNoData
		}
		return err
	}
	ch <- prometheus.MustNewConstMetric(
		pgWALSegments,
		prometheus.GaugeValue, float64(segments),
	)
	if size.Valid {
		ch <- prometheus.MustNewConstMetric(
			pgWALSize,
			prometheus.GaugeValue, float64(size.Int64),
		)
	}
	if currentLSN.Valid {
		ch <- prometheus.MustNewConstMetric(
			pgWALCurrentLSN,
			prometheus.GaugeValue, currentLSN.Float64,
		)
	}
	return nil
}
