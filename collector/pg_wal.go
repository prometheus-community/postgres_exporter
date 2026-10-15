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
	"errors"

	"github.com/lib/pq"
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

	pgWALLSNInBytes = prometheus.NewDesc(
		prometheus.BuildFQName(
			namespace,
			walSubsystem,
			"lsn_location_bytes",
		),
		"WAL Log Sequence Number in bytes",
		[]string{}, nil,
	)

	pgWALQuery = `
		SELECT
			COUNT(*) AS segments,
			SUM(size) AS size,
			(SELECT CASE
			WHEN pg_is_in_recovery() THEN
				pg_wal_lsn_diff(pg_last_wal_replay_lsn(), '0/0')::int8				
			ELSE
				pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0')::int8
			END) AS lsn_location_bytes
		FROM pg_ls_waldir()
		WHERE name ~ '^[0-9A-F]{24}$'`
)

func (c PGWALCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	db := instance.getDB()
	row := db.QueryRowContext(ctx,
		pgWALQuery,
	)

	var segments uint64
	var size sql.NullInt64
	var lsnbytes sql.NullInt64
	err := row.Scan(&segments, &size, &lsnbytes)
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
	if lsnbytes.Valid {
		ch <- prometheus.MustNewConstMetric(
			pgWALLSNInBytes,
			prometheus.GaugeValue, float64(lsnbytes.Int64),
		)
	}
	return nil
}

// isFeatureNotSupported reports whether err is a PostgreSQL
// feature_not_supported (0A000) error.
func isFeatureNotSupported(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "0A000"
}
