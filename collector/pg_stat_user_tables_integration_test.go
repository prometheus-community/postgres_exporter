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
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/promslog"
)

func TestPGStatUserTablesCollectorTotalTimes(t *testing.T) {
	dsn := os.Getenv("DATA_SOURCE_NAME")
	if dsn == "" {
		t.Skip("DATA_SOURCE_NAME not set")
	}

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	defer db.Close()

	version, _, err := queryVersion(context.Background(), db)
	if err != nil {
		t.Fatalf("queryVersion() error = %v", err)
	}

	const tableName = "pgexp_integration_user_tables"
	if _, err := db.Exec(`DROP TABLE IF EXISTS ` + tableName); err != nil {
		t.Fatalf("DROP TABLE error = %v", err)
	}
	if _, err := db.Exec(`CREATE TABLE ` + tableName + ` (id int)`); err != nil {
		t.Fatalf("CREATE TABLE error = %v", err)
	}
	defer func() {
		if _, err := db.Exec(`DROP TABLE IF EXISTS ` + tableName); err != nil {
			t.Logf("DROP TABLE error = %v", err)
		}
	}()

	if _, err := db.Exec(`VACUUM ANALYZE ` + tableName); err != nil {
		t.Fatalf("VACUUM ANALYZE error = %v", err)
	}

	inst := &instance{db: db, version: version}
	ch := make(chan prometheus.Metric)
	errCh := make(chan error, 1)
	go func() {
		c := PGStatUserTablesCollector{log: promslog.NewNopLogger()}
		errCh <- c.Update(context.Background(), inst, ch)
		close(ch)
	}()

	got := map[string]MetricResult{}
	for metric := range ch {
		m := readMetric(metric)
		if m.labels["relname"] != tableName {
			continue
		}
		got[metric.Desc().String()] = m
	}
	if err := <-errCh; err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if _, ok := got[statUserTablesSeqScan.String()]; !ok {
		t.Fatalf("pg_stat_user_tables_seq_scan not reported for table %q", tableName)
	}

	abovePG18 := version.GTE(semver.MustParse("18.0.0"))
	for _, desc := range []*prometheus.Desc{
		statUserTablesTotalVacuumTime,
		statUserTablesTotalAutovacuumTime,
		statUserTablesTotalAnalyzeTime,
		statUserTablesTotalAutoanalyzeTime,
	} {
		m, ok := got[desc.String()]
		switch {
		case abovePG18 && !ok:
			t.Errorf("%s not reported on PostgreSQL %s", desc, version)
		case abovePG18 && m.metricType != dto.MetricType_COUNTER:
			t.Errorf("%s metricType = %v, want COUNTER", desc, m.metricType)
		case abovePG18 && m.value < 0:
			t.Errorf("%s = %v, want >= 0", desc, m.value)
		case !abovePG18 && ok:
			t.Errorf("%s reported on PostgreSQL %s", desc, version)
		}
	}
}
