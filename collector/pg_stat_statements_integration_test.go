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
	"math"
	"os"
	"strings"
	"testing"

	"github.com/blang/semver/v4"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/promslog"
)

// With pg_stat_statements.track = all, PostgreSQL 14+ keeps separate entries
// for a statement run directly and run inside a function, both with the same
// queryid. The collector must report their sum.
func TestPGStatStatementsCollectorNestedStatementIntegration(t *testing.T) {
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()
	// Keep a single connection, so that SET applies to the statements below.
	db.SetMaxOpenConns(1)

	ctx := context.Background()
	version, _, err := queryVersion(ctx, db)
	if err != nil {
		t.Fatalf("queryVersion() error = %v", err)
	}
	if version.LT(semver.MustParse("14.0.0")) {
		t.Skipf("pg_stat_statements tracks nested statements separately starting with PostgreSQL 14, server is %s", version)
	}
	var libraries string
	if err := db.QueryRowContext(ctx, "SELECT current_setting('shared_preload_libraries')").Scan(&libraries); err != nil {
		t.Fatalf("reading shared_preload_libraries: %v", err)
	}
	if !strings.Contains(libraries, "pg_stat_statements") {
		t.Skip("pg_stat_statements is not in shared_preload_libraries")
	}

	for _, statement := range []string{
		"CREATE EXTENSION IF NOT EXISTS pg_stat_statements",
		// Drop entries an earlier run left in this database.
		"SELECT pg_stat_statements_reset(0, (SELECT oid FROM pg_database WHERE datname = current_database()), 0)",
		"DROP TABLE IF EXISTS pe_nested_test",
		"CREATE TABLE pe_nested_test AS SELECT generate_series(1, 10000) AS id",
		"CREATE OR REPLACE FUNCTION pg_temp.count_nested() RETURNS void LANGUAGE plpgsql AS 'BEGIN PERFORM count(*) FROM pe_nested_test; END'",
		"SET pg_stat_statements.track = 'all'",
		"SELECT count(*) FROM pe_nested_test",
		"SELECT pg_temp.count_nested()",
		"SELECT pg_temp.count_nested()",
		"SET pg_stat_statements.track = 'none'",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	defer db.Exec("DROP TABLE pe_nested_test")

	var datname, queryid string
	var entries int
	var calls, rows, seconds float64
	if err := db.QueryRowContext(ctx, `SELECT current_database(), queryid::text, count(*), sum(calls), sum(rows), sum(total_exec_time) / 1000.0
		FROM pg_stat_statements
		WHERE query = 'SELECT count(*) FROM pe_nested_test'
			AND dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
		GROUP BY queryid`).Scan(&datname, &queryid, &entries, &calls, &rows, &seconds); err != nil {
		t.Fatalf("reading pg_stat_statements: %v", err)
	}
	if entries != 2 {
		t.Fatalf("pg_stat_statements entries = %d, want a top-level and a nested one", entries)
	}

	collector := PGStatStatementsCollector{log: promslog.NewNopLogger(), includeQueryStatement: true, statementLength: 100, statementLimit: 100000}
	ch := make(chan prometheus.Metric)
	errCh := make(chan error, 1)
	go func() {
		errCh <- collector.Update(ctx, &instance{db: db, version: version}, ch)
		close(ch)
	}()

	want := map[string]float64{
		"pg_stat_statements_calls_total":   calls,
		"pg_stat_statements_rows_total":    rows,
		"pg_stat_statements_seconds_total": seconds,
	}
	got := map[string]float64{}
	var query string
	for metric := range ch {
		name := metricFamilyName(t, metric)
		result := readMetric(metric)
		// PostgreSQL 18 can give the same queryid to a statement in another database.
		if result.labels["queryid"] != queryid {
			continue
		}
		if name == "pg_stat_statements_query_id" {
			query = result.labels["query"]
		} else if _, ok := want[name]; ok && result.labels["datname"] == datname {
			got[name] = result.value
		}
	}
	if err := <-errCh; err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	for name, value := range want {
		if math.Abs(got[name]-value) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, got[name], value)
		}
	}
	if query != "SELECT count(*) FROM pe_nested_test" {
		t.Errorf("query label = %q", query)
	}
}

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
