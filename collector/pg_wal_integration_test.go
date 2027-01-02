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
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestPGWALCollectorIntegration(t *testing.T) {
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	version, _, err := queryVersion(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if version.Major < 10 {
		t.Skip("pg_ls_waldir requires PostgreSQL 10+")
	}

	t.Run("primary", func(t *testing.T) {
		// WAL can advance while the collector runs.
		position := func() float64 {
			t.Helper()
			var value float64
			if err := db.QueryRowContext(ctx, "SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0')::float8").Scan(&value); err != nil {
				t.Fatal(err)
			}
			return value
		}
		before := position()
		ch := make(chan prometheus.Metric, 4)
		if err := (PGWALCollector{}).Update(ctx, &instance{db: db, version: version}, ch); err != nil {
			t.Fatal(err)
		}
		close(ch)
		after := position()
		count := 0
		for metric := range ch {
			if metricFamilyName(t, metric) != "pg_wal_current_lsn_bytes" {
				continue
			}
			count++
			got := readMetric(metric)
			if got.metricType != dto.MetricType_GAUGE || len(got.labels) != 0 || got.value < before || got.value > after {
				t.Errorf("got %+v, want an unlabeled gauge in [%v, %v]", got, before, after)
			}
		}
		if count != 1 {
			t.Errorf("got %d WAL positions, want 1", count)
		}
	})

	// Simulate recovery inputs on the CI primary, keeping the SQL that
	// selects and converts the position intact.
	for _, tc := range []struct {
		name     string
		receive  string
		replay   string
		isAurora bool
		want     sql.NullFloat64
	}{
		{"receive preferred", "'0/800'", "'0/400'", false, sql.NullFloat64{Float64: 2048, Valid: true}},
		{"replay fallback", "NULL", "'0/400'", false, sql.NullFloat64{Float64: 1024, Valid: true}},
		{"neither available", "NULL", "NULL", false, sql.NullFloat64{}},
		{"Aurora reader", "'0/800'", "'0/400'", true, sql.NullFloat64{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := strings.NewReplacer(
				"pg_is_in_recovery()", "true",
				"pg_last_wal_receive_lsn()", tc.receive+"::pg_lsn",
				"pg_last_wal_replay_lsn()", tc.replay+"::pg_lsn",
			).Replace(pgWALQuery)
			var segments int64
			var size sql.NullInt64
			var got sql.NullFloat64
			if err := db.QueryRowContext(ctx, query, tc.isAurora).Scan(&segments, &size, &got); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("position = %v, want %v", got, tc.want)
			}
		})
	}
}
