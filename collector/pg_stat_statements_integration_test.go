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
	"maps"
	"os"
	"strings"
	"testing"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/promslog"
)

func TestPGStatStatementsOptionalCountersIntegration(t *testing.T) {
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
	var available bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('pg_stat_statements') IS NOT NULL AND 'pg_stat_statements' = ANY(string_to_array(replace(current_setting('shared_preload_libraries'), ' ', ''), ','))`).Scan(&available); err != nil {
		t.Fatal(err)
	}
	if !available {
		t.Skip("requires pg_stat_statements preloaded and installed")
	}
	// Read a temporary relation, spill a sort and insert into a logged table.
	// Keep the statement above the percentile cutoff on a fresh test server.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Statistics survive rollback. Use a unique target to identify this run.
	var xid string
	if err := tx.QueryRowContext(ctx, "SELECT txid_current()").Scan(&xid); err != nil {
		t.Fatal(err)
	}
	target := "exporter_pgss_target_" + xid
	insert := "INSERT INTO " + target + " "
	for _, q := range []string{
		"SET LOCAL work_mem = '64kB'",
		"CREATE TEMP TABLE exporter_pgss_source AS SELECT generate_series(1, 20000) AS n",
		"CREATE TABLE " + target + " (n integer)",
		insert + "SELECT n FROM exporter_pgss_source CROSS JOIN pg_sleep(0.05) ORDER BY n DESC",
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	columns := append([]string{}, expectedStatementBlocks...)
	if version.Major >= 13 {
		columns = append(columns, expectedStatementWAL...)
	}
	var user, database, id string
	dest := []any{&user, &database, &id}
	values := make([]float64, len(columns))
	for i := range values {
		dest = append(dest, &values[i])
	}
	query := "SELECT current_user, current_database(), queryid, " + strings.Join(columns, ", ") + `
		FROM pg_stat_statements
		WHERE userid = (SELECT oid FROM pg_roles WHERE rolname = current_user)
		  AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND left(query, length($1::text)) = $1`
	if err := tx.QueryRowContext(ctx, query, insert).Scan(dest...); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	want := make(map[string]float64)
	for i, column := range columns {
		want["pg_stat_statements_"+column+"_total"] = values[i]
		switch column {
		case "shared_blks_hit", "local_blks_hit", "temp_blks_read", "temp_blks_written", "wal_records", "wal_bytes":
			if values[i] <= 0 {
				t.Errorf("fixture produced no %s", column)
			}
		}
	}

	c := PGStatStatementsCollector{log: promslog.NewNopLogger(), includeBlockMetrics: true, includeWALMetrics: true, statementLimit: 100}
	ch := make(chan prometheus.Metric, 2000)
	if err := c.Update(ctx, &instance{db: db, version: version}, ch); err != nil {
		t.Fatal(err)
	}
	close(ch)
	labels := labelMap{"user": user, "datname": database, "queryid": id}
	for m := range ch {
		got := readMetric(m)
		if !maps.Equal(got.labels, labels) {
			continue
		}
		name := metricFamilyName(t, m)
		if value, ok := want[name]; ok {
			if got.metricType != dto.MetricType_COUNTER || got.value != value {
				t.Errorf("%s got %+v, want counter %g", name, got, value)
			}
			delete(want, name)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing counters for queryid %s: %v", id, want)
	}
}
