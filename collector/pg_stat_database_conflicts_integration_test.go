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
	"testing"

	"github.com/blang/semver/v4"
	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
)

// The query must match the server's pg_stat_database_conflicts columns, and
// every database must get one metric per column.
func TestPGStatDatabaseConflictsCollectorIntegration(t *testing.T) {
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()

	version, _, err := queryVersion(context.Background(), db)
	if err != nil {
		t.Fatalf("queryVersion() error = %v", err)
	}

	var databases int
	if err := db.QueryRow(`SELECT count(*) FROM pg_stat_database_conflicts`).Scan(&databases); err != nil {
		t.Fatalf("counting pg_stat_database_conflicts rows: %v", err)
	}

	inst := &instance{db: db, version: version}
	ch := make(chan prometheus.Metric)
	errCh := make(chan error, 1)
	go func() {
		errCh <- PGStatDatabaseConflictsCollector{}.Update(context.Background(), inst, ch)
		close(ch)
	}()

	perDesc := map[string]int{}
	for metric := range ch {
		perDesc[metric.Desc().String()]++
	}
	if err := <-errCh; err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	descs := []*prometheus.Desc{
		statDatabaseConflictsTablespaceDesc,
		statDatabaseConflictsLockDesc,
		statDatabaseConflictsSnapshotDesc,
		statDatabaseConflictsBufferpinDesc,
		statDatabaseConflictsDeadlockDesc,
	}
	if version.GTE(semver.MustParse("16.0.0")) {
		descs = append(descs, statDatabaseConflictsActiveLogicalslotDesc)
	}
	if len(perDesc) != len(descs) {
		t.Errorf("got %d metric names, want %d on PostgreSQL %s", len(perDesc), len(descs), version)
	}
	for _, desc := range descs {
		if got := perDesc[desc.String()]; got != databases {
			t.Errorf("%s: got %d metrics, want one per database (%d)", desc, got, databases)
		}
	}
}
