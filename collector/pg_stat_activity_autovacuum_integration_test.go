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
	"slices"
	"testing"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func TestPGStatActivityAutovacuumCollectorSplitsSchemaAndRelation(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()

	var datname string
	if err := db.QueryRow(`SELECT current_database()`).Scan(&datname); err != nil {
		t.Fatalf("querying current_database(): %v", err)
	}

	// pg_stat_activity keeps the text of the last statement of a session even
	// when it fails to parse, so a transaction with a failed statement can
	// stand in for a running autovacuum worker. The savepoint keeps xact_start
	// set after the error.
	for _, query := range []string{
		"autovacuum: VACUUM ANALYZE mob.datacdr",
		"autovacuum: VACUUM postpaid.datacdr",
		"autovacuum: VACUUM ANALYZE A schema.datacdr",
		"autovacuum: VACUUM B schema.datacdr",
		"autovacuum: ANALYZE C schema.datacdr",
		"autovacuum: BRIN summarize D schema.datacdr",
		// Anti-wraparound vacuums and BRIN work items carry a suffix after the
		// relation name (autovacuum.c).
		"autovacuum: VACUUM ANALYZE E schema.datacdr (to prevent wraparound)",
		"autovacuum: BRIN summarize F schema.datacdr 4096",
		// A table name ending in a number is not a BRIN block number.
		"autovacuum: VACUUM G schema.datacdr 2024",
	} {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("Conn() error = %v", err)
		}
		defer conn.Close()
		for _, stmt := range []string{"BEGIN", "SAVEPOINT s"} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				t.Fatalf("%s error = %v", stmt, err)
			}
		}
		conn.ExecContext(ctx, query) // fails to parse, only its text is recorded
	}

	// The labels must not depend on how the exporter's session parses string
	// literals.
	for _, scs := range []string{"on", "off"} {
		t.Run("standard_conforming_strings="+scs, func(t *testing.T) {
			collectorDB, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
			if err != nil {
				t.Fatalf("sql.Open() error = %v", err)
			}
			defer collectorDB.Close()
			collectorDB.SetMaxOpenConns(1)
			if _, err := collectorDB.ExecContext(ctx, "SET standard_conforming_strings = "+scs); err != nil {
				t.Fatalf("SET standard_conforming_strings error = %v", err)
			}
			assertAutovacuumLabels(t, ctx, collectorDB, datname)
		})
	}
}

func assertAutovacuumLabels(t *testing.T, ctx context.Context, db *sql.DB, datname string) {
	t.Helper()
	ch := make(chan prometheus.Metric, 100)
	c := PGStatActivityAutovacuumCollector{log: promslog.NewNopLogger()}
	if err := c.Update(ctx, &instance{db: db}, ch); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	close(ch)

	var got []labelMap
	for m := range ch {
		got = append(got, readMetric(m).labels)
	}
	for schemaname, relname := range map[string]string{
		"mob": "datacdr", "postpaid": "datacdr", "A schema": "datacdr", "B schema": "datacdr",
		"C schema": "datacdr", "D schema": "datacdr", "E schema": "datacdr", "F schema": "datacdr",
		"G schema": "datacdr 2024",
	} {
		want := labelMap{"datname": datname, "schemaname": schemaname, "relname": relname}
		if !slices.ContainsFunc(got, func(l labelMap) bool { return maps.Equal(l, want) }) {
			t.Errorf("no series with labels %v in %v", want, got)
		}
	}
}
