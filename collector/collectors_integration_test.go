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
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/promslog"

	"github.com/prometheus-community/postgres_exporter/config"
)

type collectorSQLCase struct {
	metric  string
	kind    dto.MetricType
	empty   bool
	wantErr error
	skip    string
}

// Every registered collector needs a case, even if its SQL cannot run on
// the PostgreSQL versions used in CI.
func collectorSQLCases(major uint64) map[string]collectorSQLCase {
	metric := func(name string, kind dto.MetricType) collectorSQLCase {
		return collectorSQLCase{metric: name, kind: kind}
	}
	optional := collectorSQLCase{}
	unsupported := collectorSQLCase{empty: true}
	aurora := collectorSQLCase{empty: true, wantErr: ErrNoData}
	want := map[string]collectorSQLCase{
		databaseSubsystem:                metric("pg_database_connection_limit", dto.MetricType_GAUGE),
		databaseWraparoundSubsystem:      metric("pg_database_wraparound_age_datfrozenxid", dto.MetricType_GAUGE),
		locksSubsystem:                   metric("pg_locks_count", dto.MetricType_GAUGE),
		longRunningTransactionsSubsystem: metric("pg_long_running_transactions", dto.MetricType_GAUGE),
		postmasterSubsystem:              metric("pg_postmaster_start_time_seconds", dto.MetricType_GAUGE),
		processIdleSubsystem:             metric("pg_process_idle_seconds", dto.MetricType_HISTOGRAM),
		replicationSubsystem:             metric("pg_replication_is_replica", dto.MetricType_GAUGE),
		replicationSlotsSubsystem:        metric("pg_replication_slots_slot_is_active", dto.MetricType_GAUGE),
		rolesSubsystem:                   metric("pg_roles_connection_limit", dto.MetricType_GAUGE),
		settingsSubsystem:                metric("pg_settings_max_connections", dto.MetricType_GAUGE),
		statActivitySubsystem:            metric("pg_stat_activity_count", dto.MetricType_GAUGE),
		statArchiverSubsystem:            metric("pg_stat_archiver_archived_count", dto.MetricType_COUNTER),
		bgWriterSubsystem:                metric("pg_stat_bgwriter_buffers_alloc_total", dto.MetricType_COUNTER),
		statDatabaseSubsystem:            metric("pg_stat_database_numbackends", dto.MetricType_GAUGE),
		userTableSubsystem:               metric("pg_stat_user_tables_seq_scan", dto.MetricType_COUNTER),
		statioUserIndexesSubsystem:       metric("pg_statio_user_indexes_idx_blks_read_total", dto.MetricType_COUNTER),
		statioUserTableSubsystem:         metric("pg_statio_user_tables_heap_blocks_read", dto.MetricType_COUNTER),
		versionSubsystem:                 metric("pg_static", dto.MetricType_UNTYPED),
		walSubsystem:                     metric("pg_wal_segments", dto.MetricType_GAUGE),

		// An idle primary has no guaranteed autovacuum, standby or WAL receiver.
		statActivityAutovacuumSubsystem: optional,
		progressVacuumSubsystem:         optional,
		statReplicationSubsystem:        optional,
		statWalReceiverSubsystem:        optional,

		xlogLocationSubsystem:       unsupported, // PostgreSQL < 10 only.
		buffercacheSummarySubsystem: unsupported, // PostgreSQL >= 16.
		statCheckpointerSubsystem:   unsupported, // PostgreSQL >= 17.
		statStatementsSubsystem:     {skip: "requires pg_stat_statements in shared_preload_libraries"},

		// Exercise the non-Aurora guards on stock PostgreSQL.
		auroraInstanceSubsystem:                aurora,
		auroraStatBgwriterSubsystem:            aurora,
		auroraGlobalDBInstanceStatusSubsystem:  aurora,
		auroraGlobalDBStatusSubsystem:          aurora,
		auroraStatGetDBCommitLatencySubsystem:  aurora,
		auroraStatOptimizedReadsCacheSubsystem: aurora,
		auroraStatDMLActivitySubsystem:         aurora,
		auroraStatDatabaseSubsystem:            aurora,
		auroraStatSystemWaitsSubsystem:         aurora,
		auroraReplicaStatusSubsystem:           aurora,
		auroraStatLogicalWalCacheSubsystem:     aurora,
	}
	if major >= 16 {
		want[buffercacheSummarySubsystem] = metric("pg_buffercache_summary_buffers_dirty", dto.MetricType_GAUGE)
	}
	if major >= 17 {
		want[statCheckpointerSubsystem] = metric("pg_stat_checkpointer_buffers_written_total", dto.MetricType_COUNTER)
	}
	return want
}

func TestAllCollectorSQL(t *testing.T) {
	inst := collectorSQLFixture(t)
	cases := collectorSQLCases(inst.version.Major)
	for name := range cases {
		if _, ok := factories[name]; !ok {
			t.Errorf("SQL test case for unregistered collector %q", name)
		}
	}
	cfg := collectorConfig{
		logger:                        promslog.NewNopLogger(),
		longRunningTransactionsConfig: defaultLongRunningTransactionsConfig(),
		pgStatStatementsConfig:        defaultPGStatStatementsConfig(),
	}

	for _, role := range []string{"admin", "pg_monitor"} {
		t.Run(role, func(t *testing.T) {
			if role == "pg_monitor" {
				// instance.setup limits this pool to one connection. Verify
				// the role after all queries in case it was reconnected.
				if _, err := inst.db.ExecContext(t.Context(), "SET ROLE pg_monitor"); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(factories)) {
				t.Run(name, func(t *testing.T) {
					tc, ok := cases[name]
					if !ok {
						t.Fatalf("no SQL test case for registered collector %q", name)
					}
					if tc.skip != "" {
						t.Skip(tc.skip)
					}
					c, err := factories[name].create(cfg)
					if err != nil {
						t.Fatal(err)
					}
					tc.check(t, c, inst)
				})
			}
			if role == "pg_monitor" {
				var current string
				if err := inst.db.QueryRowContext(t.Context(), "SELECT current_user").Scan(&current); err != nil {
					t.Fatal(err)
				}
				if current != role {
					t.Errorf("current_user = %q, want %q", current, role)
				}
			}
		})
	}
}

// Capture a single Update. Describe and Collect must see the same samples
// without running the SQL twice.
func (tc collectorSQLCase) check(t *testing.T, c Collector, inst *instance) {
	t.Helper()
	ch := make(chan prometheus.Metric)
	done := make(chan error, 1)
	go func() {
		done <- c.Update(t.Context(), inst, ch)
		close(ch)
	}()
	var samples collectedMetrics
	for m := range ch {
		samples = append(samples, m)
	}
	if err := <-done; !errors.Is(err, tc.wantErr) {
		t.Fatalf("Update() error = %v, want %v", err, tc.wantErr)
	}

	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(samples); err != nil {
		t.Fatalf("Register: %v", err)
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if tc.empty && len(families) != 0 {
		t.Errorf("got %d metric families on PostgreSQL %s, want none", len(families), inst.version)
	}
	if tc.metric == "" {
		return
	}
	i := slices.IndexFunc(families, func(f *dto.MetricFamily) bool { return f.GetName() == tc.metric })
	if i < 0 {
		t.Fatalf("missing %s", tc.metric)
	}
	f := families[i]
	if f.GetType() != tc.kind {
		t.Errorf("%s type = %s, want %s", tc.metric, f.GetType(), tc.kind)
	}
	// Check the fixtures themselves, even when the server has other databases or slots.
	for _, m := range f.GetMetric() {
		labels := prometheus.Labels{}
		for _, l := range m.GetLabel() {
			labels[l.GetName()] = l.GetValue()
		}
		switch tc.metric {
		case "pg_replication_slots_slot_is_active":
			if !maps.Equal(labels, prometheus.Labels{"slot_name": inst.database, "slot_type": "physical"}) {
				continue
			}
			if v := m.GetGauge().GetValue(); v != 1 {
				t.Errorf("temporary slot active = %g, want 1", v)
			}
		case "pg_stat_user_tables_seq_scan":
			if !maps.Equal(labels, prometheus.Labels{"datname": inst.database, "schemaname": "public", "relname": "fixture"}) {
				continue
			}
			if v := m.GetCounter().GetValue(); v != 0 {
				t.Errorf("unused table seq_scan = %g, want 0", v)
			}
		case "pg_statio_user_indexes_idx_blks_read_total":
			if !maps.Equal(labels, prometheus.Labels{"schemaname": "public", "relname": "fixture", "indexrelname": "fixture_pkey"}) {
				continue
			}
		}
		return
	}
	t.Errorf("no %s series for fixture in %q", tc.metric, inst.database)
}

// newCollectorTestDatabase creates a fresh database and keeps a connection
// to the original database. Run only on a disposable PostgreSQL cluster.
func newCollectorTestDatabase(t *testing.T) (*instance, *sql.Conn) {
	t.Helper()
	dsn := os.Getenv("DATA_SOURCE_NAME")
	if dsn == "" {
		t.Skip("DATA_SOURCE_NAME not set")
	}
	ctx := t.Context()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(config.RedactError(err, dsn))
	}
	t.Cleanup(func() { db.Close() })
	admin, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(config.RedactError(err, dsn))
	}
	t.Cleanup(func() { admin.Close() })

	var pid int
	if err := admin.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("pe_collectors_%d", pid)
	// The exporter package can run concurrently and expects to discover
	// just the original databases. Template databases are not discovered.
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name+" IS_TEMPLATE true"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		// A template cannot be dropped. Keep it out of discovery while
		// clearing that flag by disabling connections in the same statement.
		if _, err := admin.ExecContext(cleanup, "ALTER DATABASE "+name+" IS_TEMPLATE false ALLOW_CONNECTIONS false"); err != nil {
			t.Error(err)
			return
		}
		if _, err := admin.ExecContext(cleanup, "DROP DATABASE "+name); err != nil {
			t.Error(err)
		}
	})

	inst, err := (&instance{dsn: dsn}).withDatabase(name)
	if err != nil {
		t.Fatal("constructing fixture DSN failed")
	}
	t.Cleanup(func() { inst.Close() })
	if err := inst.setup(ctx); err != nil {
		t.Fatal(config.RedactError(err, inst.dsn))
	}
	return inst, admin
}

// The admin session also supplies an idle backend for process_idle.
func collectorSQLFixture(t *testing.T) *instance {
	t.Helper()
	ctx := t.Context()
	inst, admin := newCollectorTestDatabase(t)
	// The physical slot belongs to the admin session and goes away on disconnect.
	if _, err := admin.ExecContext(ctx, "SELECT pg_create_physical_replication_slot($1, false, true)", inst.database); err != nil {
		t.Fatal(err)
	}

	if _, err := inst.db.ExecContext(ctx, "CREATE TABLE public.fixture (id integer PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if inst.version.Major >= 16 {
		if _, err := inst.db.ExecContext(ctx, "CREATE EXTENSION pg_buffercache"); err != nil {
			t.Fatal(err)
		}
	}
	return inst
}
