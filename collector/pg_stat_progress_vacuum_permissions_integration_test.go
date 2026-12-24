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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
)

func TestPGStatProgressVacuumCollectorHiddenVacuums(t *testing.T) {
	const (
		role   = "pgexp_integration_vacuum_role"
		prefix = "pgexp_integration_vacuum_table_"
	)
	tables := []string{prefix + "a", prefix + "b"}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	open := func() *sql.DB {
		db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
		if err != nil {
			t.Fatalf("sql.Open() error = %v", err)
		}
		return db
	}
	db := open()
	defer db.Close()

	cleanup := []string{"DROP TABLE IF EXISTS " + strings.Join(tables, ", "), "DROP ROLE IF EXISTS " + role}
	defer func() {
		for _, stmt := range cleanup {
			if _, err := db.Exec(stmt); err != nil {
				t.Logf("%s: %v", stmt, err)
			}
		}
	}()
	setup := append(slices.Clone(cleanup), "CREATE ROLE "+role)
	for _, table := range tables {
		setup = append(setup, "CREATE TABLE "+table+" WITH (autovacuum_enabled = off) AS SELECT generate_series(1, 20000) AS id")
	}
	for _, stmt := range setup {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	// The cost settings make both vacuums sleep on every page, so they are
	// still running when the collector is called.
	vacuumCtx, stopVacuums := context.WithCancel(ctx)
	var vacuums sync.WaitGroup
	defer func() {
		stopVacuums()
		vacuums.Wait()
	}()
	for _, table := range tables {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatalf("Conn() error = %v", err)
		}
		if _, err := conn.ExecContext(ctx, "SET vacuum_cost_delay = 100; SET vacuum_cost_limit = 1"); err != nil {
			t.Fatalf("slowing down the vacuum: %v", err)
		}
		vacuums.Go(func() {
			defer conn.Close()
			// The vacuum is canceled at the end of the test.
			if _, err := conn.ExecContext(vacuumCtx, "VACUUM "+table); err != nil && vacuumCtx.Err() == nil {
				t.Errorf("VACUUM %s: %v", table, err)
			}
		})
	}
	for running := 0; running < len(tables); time.Sleep(10 * time.Millisecond) {
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM pg_stat_progress_vacuum WHERE relid::regclass::text LIKE $1", prefix+"%").Scan(&running); err != nil {
			t.Fatalf("waiting for the vacuums to start: %v", err)
		}
	}

	limitedDB := open()
	defer limitedDB.Close()
	limitedDB.SetMaxOpenConns(1) // SET ROLE only affects one connection
	if _, err := limitedDB.ExecContext(ctx, "SET ROLE "+role); err != nil {
		t.Fatalf("SET ROLE error = %v", err)
	}

	for _, tt := range []struct {
		name string
		db   *sql.DB
		want []string
	}{
		{name: "vacuums are visible", db: db, want: tables},
		{name: "vacuums are hidden", db: limitedDB},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Only a registry detects duplicate series.
			reg := prometheus.NewRegistry()
			reg.MustRegister(asPrometheusCollector(&PGStatProgressVacuumCollector{}, &instance{db: tt.db}))
			mfs, err := reg.Gather()
			if err != nil {
				t.Fatalf("Gather() error = %v", err)
			}

			var got []string
			for _, mf := range mfs {
				if mf.GetName() != "pg_stat_progress_vacuum_heap_blks" {
					continue
				}
				for _, m := range mf.GetMetric() {
					for _, l := range m.GetLabel() {
						// Autovacuum may be working on other tables.
						if l.GetName() == "relname" && (l.GetValue() == "unknown" || strings.HasPrefix(l.GetValue(), prefix)) {
							got = append(got, l.GetValue())
						}
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("reported vacuums = %v, want %v", got, tt.want)
			}
		})
	}
}
