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
	registerCollector(progressBasebackupSubsystem, serverScope, NewPGStatProgressBasebackupCollector)
}

type PGStatProgressBasebackupCollector struct{}

func NewPGStatProgressBasebackupCollector(collectorConfig) (Collector, error) {
	return &PGStatProgressBasebackupCollector{}, nil
}

const statProgressBasebackupQuery = `SELECT pid, phase, backup_total, backup_streamed,
	tablespaces_total, tablespaces_streamed
FROM pg_catalog.pg_stat_progress_basebackup
WHERE phase IS NOT NULL`

func basebackupDesc(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(prometheus.BuildFQName(namespace, progressBasebackupSubsystem, name), help, labels, nil)
}

var basebackupPhase = basebackupDesc("phase", "Current phase of the base backup (1 = active).", "pid", "phase")

var basebackupDescs = [...]*prometheus.Desc{
	basebackupDesc("estimated_bytes", "Estimated size of the base backup in bytes.", "pid"),
	basebackupDesc("streamed_bytes", "Bytes streamed so far for the base backup.", "pid"),
	basebackupDesc("tablespaces", "Number of tablespaces to stream for the base backup.", "pid"),
	basebackupDesc("tablespaces_streamed", "Number of tablespaces streamed so far for the base backup.", "pid"),
}

func (c *PGStatProgressBasebackupCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	if instance.version.Major < 13 {
		return nil
	}

	rows, err := instance.getDB().QueryContext(ctx, statProgressBasebackupQuery)
	if err != nil {
		return err
	}
	defer rows.Close()

	var metrics []prometheus.Metric
	for rows.Next() {
		var pid, phase string
		var values [len(basebackupDescs)]sql.NullFloat64
		if err := rows.Scan(&pid, &phase, &values[0], &values[1], &values[2], &values[3]); err != nil {
			return err
		}
		metrics = append(metrics, prometheus.MustNewConstMetric(basebackupPhase, prometheus.GaugeValue, 1, pid, phase))
		for i, value := range values {
			if value.Valid {
				metrics = append(metrics, prometheus.MustNewConstMetric(basebackupDescs[i], prometheus.GaugeValue, value.Float64, pid))
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, metric := range metrics {
		ch <- metric
	}
	return nil
}
