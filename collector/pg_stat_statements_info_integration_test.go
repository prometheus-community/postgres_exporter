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
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/blang/semver/v4"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestPGStatStatementsInfoCollectorIntegration(t *testing.T) {
	tests := []struct {
		name      string
		extension string // statement that installs the extension
		hasView   bool   // whether it includes the view on PostgreSQL 14+
	}{
		{name: "extension not installed"},
		{name: "extension older than 1.9", extension: "CREATE EXTENSION pg_stat_statements VERSION '1.8'"},
		{name: "default extension version", extension: "CREATE EXTENSION pg_stat_statements", hasView: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
			if err != nil {
				t.Fatalf("sql.Open() error = %v", err)
			}
			defer db.Close()
			// Keep a single connection, so that everything below runs in one
			// transaction. It is never committed: closing the connection
			// restores the extension to its previous state.
			db.SetMaxOpenConns(1)

			ctx := context.Background()
			version, _, err := queryVersion(ctx, db)
			if err != nil {
				t.Fatalf("queryVersion() error = %v", err)
			}
			var libraries string
			if err := db.QueryRowContext(ctx, "SELECT current_setting('shared_preload_libraries')").Scan(&libraries); err != nil {
				t.Fatalf("reading shared_preload_libraries: %v", err)
			}
			preloaded := strings.Contains(libraries, "pg_stat_statements")

			for _, statement := range []string{"BEGIN", "DROP EXTENSION IF EXISTS pg_stat_statements CASCADE", test.extension} {
				if statement == "" {
					continue
				}
				if _, err := db.ExecContext(ctx, statement); err != nil {
					t.Fatalf("%s: %v", statement, err)
				}
			}

			ch := make(chan prometheus.Metric, 2)
			err = PGStatStatementsInfoCollector{}.Update(ctx, &instance{db: db, version: version}, ch)
			close(ch)

			got := make(map[string]dto.MetricType)
			for metric := range ch {
				result := readMetric(metric)
				if len(result.labels) != 0 {
					t.Errorf("%s labels = %v, want no labels", metricFamilyName(t, metric), result.labels)
				}
				got[metricFamilyName(t, metric)] = result.metricType
			}

			want := map[string]dto.MetricType{}
			switch {
			case !test.hasView || version.LT(semver.MustParse("14.0.0")):
				if !errors.Is(err, ErrNoData) {
					t.Errorf("Update() error = %v, want %v", err, ErrNoData)
				}
			case !preloaded:
				if !isObjectNotInPrerequisiteState(err) {
					t.Errorf("Update() error = %v, want object_not_in_prerequisite_state", err)
				}
			default:
				if err != nil {
					t.Errorf("Update() error = %v", err)
				}
				want["pg_stat_statements_info_dealloc_total"] = dto.MetricType_COUNTER
				want["pg_stat_statements_info_stats_reset_timestamp_seconds"] = dto.MetricType_GAUGE
			}
			if len(got) != len(want) {
				t.Errorf("got metrics %v, want %v", got, want)
			}
			for name, metricType := range want {
				if got[name] != metricType {
					t.Errorf("%s type = %s, want %s", name, got[name], metricType)
				}
			}
		})
	}
}
