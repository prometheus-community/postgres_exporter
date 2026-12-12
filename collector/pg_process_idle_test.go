// Copyright 2026 The Prometheus Authors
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
package collector

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func processIdleColumns() []string {
	return []string{"state", "application_name", "seconds_sum", "seconds_count", "seconds", "seconds_bucket"}
}

func collectProcessIdle(t *testing.T, rows *sqlmock.Rows) ([]*dto.Metric, error) {
	t.Helper()

	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("Error opening a stub db connection: %s", err)
	}
	defer db.Close()

	mock.ExpectQuery(sanitizeQuery(pgProcessIdleQuery)).WillReturnRows(rows)

	ch := make(chan prometheus.Metric, 16)
	updateErr := PGProcessIdleCollector{}.Update(context.Background(), &instance{db: db}, ch)
	close(ch)

	var out []*dto.Metric
	for m := range ch {
		pb := &dto.Metric{}
		if err := m.Write(pb); err != nil {
			t.Fatalf("Error writing metric: %s", err)
		}
		out = append(out, pb)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled exceptions: %s", err)
	}
	return out, updateErr
}

func TestPGProcessIdleCollectorEmitsEveryGroup(t *testing.T) {
	rows := sqlmock.NewRows(processIdleColumns()).
		AddRow("idle", "app_a", 10.0, 2, "{1,5}", "{1,2}").
		AddRow("idle in transaction", "app_b", 7.0, 1, "{1,5}", "{0,1}")

	metrics, err := collectProcessIdle(t, rows)
	if err != nil {
		t.Fatalf("Error calling PGProcessIdleCollector.Update: %s", err)
	}
	if len(metrics) != 2 {
		t.Fatalf("got %d histograms, want one per (state, application_name) row: 2", len(metrics))
	}

	got := map[string]uint64{}
	for _, m := range metrics {
		labels := map[string]string{}
		for _, l := range m.GetLabel() {
			labels[l.GetName()] = l.GetValue()
		}
		got[labels["state"]+"/"+labels["application_name"]] = m.GetHistogram().GetSampleCount()
	}
	want := map[string]uint64{"idle/app_a": 2, "idle in transaction/app_b": 1}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("histogram %q sample count = %d, want %d (got %v)", k, got[k], v, got)
		}
	}
}

func TestPGProcessIdleCollectorNoIdleSessions(t *testing.T) {
	metrics, err := collectProcessIdle(t, sqlmock.NewRows(processIdleColumns()))
	if err != nil {
		t.Fatalf("a server with no idle sessions must not fail the collector: %s", err)
	}
	if len(metrics) != 0 {
		t.Fatalf("got %d histograms, want none", len(metrics))
	}
}
