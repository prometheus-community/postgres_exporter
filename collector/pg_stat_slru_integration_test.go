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

//go:build integration

package collector

import (
	"database/sql"
	"os"
	"testing"

	"github.com/blang/semver/v4"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestPGStatSLRUCollectorIntegration(t *testing.T) {
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()

	ctx := t.Context()
	version, _, err := queryVersion(ctx, db)
	if err != nil {
		t.Fatalf("queryVersion() error = %v", err)
	}
	if version.LT(semver.MustParse("13.0.0")) {
		t.Skipf("pg_stat_slru is available starting with PostgreSQL 13, server is %s", version)
	}

	// Read the live counters before scraping. They can increase between queries.
	rows, err := db.QueryContext(ctx, `SELECT name, blks_zeroed, blks_hit, blks_read, blks_written,
		blks_exists, flushes, truncates, extract(epoch FROM stats_reset) FROM pg_catalog.pg_stat_slru`)
	if err != nil {
		t.Fatalf("reading pg_stat_slru: %v", err)
	}
	defer rows.Close()

	type series struct{ metric, cache string }
	const resetMetric = "pg_stat_slru_stats_reset_timestamp_seconds"
	want := make(map[series]float64)
	for rows.Next() {
		var cache string
		var zeroed, hit, read, written, exists, flushes, truncates float64
		var reset sql.NullFloat64
		if err := rows.Scan(&cache, &zeroed, &hit, &read, &written, &exists, &flushes, &truncates, &reset); err != nil {
			t.Fatalf("scanning pg_stat_slru: %v", err)
		}
		want[series{"pg_stat_slru_blks_zeroed_total", cache}] = zeroed
		want[series{"pg_stat_slru_blks_hit_total", cache}] = hit
		want[series{"pg_stat_slru_blks_read_total", cache}] = read
		want[series{"pg_stat_slru_blks_written_total", cache}] = written
		want[series{"pg_stat_slru_blks_exists_total", cache}] = exists
		want[series{"pg_stat_slru_flushes_total", cache}] = flushes
		want[series{"pg_stat_slru_truncates_total", cache}] = truncates
		if reset.Valid {
			want[series{resetMetric, cache}] = reset.Float64
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterating pg_stat_slru: %v", err)
	}

	transactionCache := "Xact"
	if version.GE(semver.MustParse("17.0.0")) {
		transactionCache = "transaction"
	}
	if _, ok := want[series{"pg_stat_slru_blks_hit_total", transactionCache}]; !ok {
		t.Fatalf("pg_stat_slru missing cache %q on PostgreSQL %s", transactionCache, version)
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(asPrometheusCollector(PGStatSLRUCollector{}, &instance{db: db, version: version}))
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, family := range families {
		name := family.GetName()
		for _, metric := range family.Metric {
			if len(metric.Label) != 1 || metric.Label[0].GetName() != "name" {
				t.Errorf("%s labels = %v, want only name", name, metric.Label)
				continue
			}
			key := series{name, metric.Label[0].GetValue()}
			value, ok := want[key]
			if !ok {
				t.Errorf("unexpected series %v", key)
				continue
			}
			delete(want, key)
			if name == resetMetric {
				if family.GetType() != dto.MetricType_GAUGE || metric.GetGauge().GetValue() != value {
					t.Errorf("%v = %v, want gauge %v", key, metric, value)
				}
			} else if family.GetType() != dto.MetricType_COUNTER || metric.GetCounter().GetValue() < value {
				t.Errorf("%v = %v, want counter >= %v", key, metric, value)
			}
		}
	}
	for key := range want {
		t.Errorf("missing series %v", key)
	}
}
