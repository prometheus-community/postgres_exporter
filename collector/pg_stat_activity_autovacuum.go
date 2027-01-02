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
	"log/slog"

	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(statActivityAutovacuumSubsystem, serverScope, NewPGStatActivityAutovacuumCollector)
}

type PGStatActivityAutovacuumCollector struct {
	log *slog.Logger
}

func NewPGStatActivityAutovacuumCollector(config collectorConfig) (Collector, error) {
	return &PGStatActivityAutovacuumCollector{log: config.logger}, nil
}

var (
	statActivityAutovacuumAgeInSeconds = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statActivityAutovacuumSubsystem, "timestamp_seconds"),
		"Start timestamp of the vacuum process in seconds",
		[]string{"datname", "schemaname", "relname"},
		prometheus.Labels{},
	)

	// Autovacuum reports its activity as "autovacuum: <command> <schema>.<relation>",
	// followed by " (to prevent wraparound)" for anti-wraparound vacuums and by
	// the block number for BRIN summarize work items. The suffix is stripped so
	// relname holds just the relation name.
	statActivityAutovacuumQuery = `
    SELECT
		COALESCE(datname, '') AS datname,
		SPLIT_PART(REGEXP_REPLACE(query, '^autovacuum: (VACUUM( ANALYZE)?|ANALYZE|BRIN summarize) ', ''), '.', 1) AS schemaname,
		CASE
			WHEN query LIKE 'autovacuum: BRIN summarize %'
				THEN REGEXP_REPLACE(SPLIT_PART(query, '.', 2), ' [0-9]+$', '')
			ELSE REGEXP_REPLACE(SPLIT_PART(query, '.', 2), ' [(]to prevent wraparound[)]$', '')
		END AS relname,
		EXTRACT(EPOCH FROM xact_start) AS timestamp_seconds
    FROM
    	pg_catalog.pg_stat_activity
    WHERE
		query LIKE 'autovacuum:%'
	`
)

func (c PGStatActivityAutovacuumCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	db := instance.getDB()
	rows, err := db.QueryContext(ctx,
		statActivityAutovacuumQuery)

	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var datname, schemaname, relname string
		var ageInSeconds sql.NullFloat64

		if err := rows.Scan(&datname, &schemaname, &relname, &ageInSeconds); err != nil {
			return err
		}

		if !ageInSeconds.Valid {
			c.log.Debug("Skipping collecting metric because it has no xact_start")
			continue
		}

		ch <- prometheus.MustNewConstMetric(
			statActivityAutovacuumAgeInSeconds,
			prometheus.GaugeValue,
			ageInSeconds.Float64, datname, schemaname, relname,
		)
	}

	return rows.Err()
}
