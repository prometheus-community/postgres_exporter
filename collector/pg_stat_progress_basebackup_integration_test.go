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
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestPGStatProgressBasebackupIntegration(t *testing.T) {
	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // Keep SET ROLE and the collector on the same session.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	version, _, err := queryVersion(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if version.Major < 13 {
		t.Skip("requires PostgreSQL 13+")
	}
	inst := &instance{db: db, version: version}
	scrape := func() []prometheus.Metric {
		t.Helper()
		ch := make(chan prometheus.Metric)
		done := make(chan error, 1)
		go func() {
			done <- (&PGStatProgressBasebackupCollector{}).Update(ctx, inst, ch)
			close(ch)
		}()
		var metrics []prometheus.Metric
		for m := range ch {
			metrics = append(metrics, m)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		return metrics
	}

	// CI exercises the real view on an idle server. For the live check, keep
	// pg_basebackup running on a dedicated server and set TEST_LIVE_BASEBACKUP=1.
	metrics := scrape()
	if os.Getenv("TEST_LIVE_BASEBACKUP") != "1" {
		if len(metrics) != 0 {
			t.Fatalf("expected an idle server, got %d metrics", len(metrics))
		}
		return
	}

	var pid string
	if err := db.QueryRowContext(ctx, `SELECT pid FROM pg_catalog.pg_stat_progress_basebackup
		WHERE phase IS NOT NULL ORDER BY pid LIMIT 1`).Scan(&pid); err != nil {
		t.Fatalf("expected a visible live backup: %v", err)
	}
	var phase, streamed bool
	for _, m := range metrics {
		got := readMetric(m)
		if got.labels["pid"] != pid {
			continue
		}
		if got.metricType != dto.MetricType_GAUGE {
			t.Fatalf("expected gauge for %v", m.Desc())
		}
		switch {
		case strings.Contains(m.Desc().String(), `fqName: "pg_stat_progress_basebackup_phase"`):
			phase = len(got.labels) == 2 && got.labels["phase"] != "" && got.value == 1
		case strings.Contains(m.Desc().String(), `fqName: "pg_stat_progress_basebackup_streamed_bytes"`):
			streamed = len(got.labels) == 1 && got.value >= 0
		}
	}
	if !phase || !streamed {
		t.Fatalf("missing or invalid progress for PID %s: phase=%t streamed=%t", pid, phase, streamed)
	}

	// This predefined role can read settings but has no access to other
	// roles' progress details. Check visibility on both sides of Update so
	// a backup finishing during the scrape cannot give a false pass.
	if _, err := db.ExecContext(ctx, "SET ROLE pg_read_all_settings"); err != nil {
		t.Fatal(err)
	}
	checkHidden := func() {
		t.Helper()
		var hidden bool
		if err := db.QueryRowContext(ctx, `SELECT phase IS NULL
			FROM pg_catalog.pg_stat_progress_basebackup WHERE pid = $1`, pid).Scan(&hidden); err != nil {
			t.Fatalf("expected backup PID %s to remain active: %v", pid, err)
		}
		if !hidden {
			t.Fatalf("restricted role can see phase for PID %s", pid)
		}
	}
	checkHidden()
	if got := scrape(); len(got) != 0 {
		t.Fatalf("restricted role received %d metrics", len(got))
	}
	checkHidden()
}
