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

package collector

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/blang/semver/v4"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func TestPGStatProgressBasebackupCollector(t *testing.T) {
	type sample struct {
		name, pid, phase string
		value            float64
	}
	columns := []string{"pid", "phase", "backup_total", "backup_streamed", "tablespaces_total", "tablespaces_streamed"}
	const phase = "streaming database files"
	valid := func() *sqlmock.Rows {
		return sqlmock.NewRows(columns).AddRow(101, phase, int64(5000000000), 4200, 6, 0)
	}
	for _, tc := range []struct {
		name    string
		major   uint64
		rows    *sqlmock.Rows
		wantErr bool
		want    []sample
	}{
		{name: "unsupported", major: 12},
		{name: "idle", major: 13, rows: sqlmock.NewRows(columns)},
		{name: "same phase with one unknown estimate", major: 13, rows: valid().AddRow(102, phase, nil, 30, 2, 1), want: []sample{
			{"phase", "101", phase, 1},
			{"estimated_bytes", "101", "", 5000000000},
			{"streamed_bytes", "101", "", 4200},
			{"tablespaces", "101", "", 6},
			{"tablespaces_streamed", "101", "", 0},
			{"phase", "102", phase, 1},
			{"streamed_bytes", "102", "", 30},
			{"tablespaces", "102", "", 2},
			{"tablespaces_streamed", "102", "", 1},
		}},
		{name: "initializing", major: 13, rows: sqlmock.NewRows(columns).AddRow(103, "initializing", nil, 0, nil, nil), want: []sample{
			{"phase", "103", "initializing", 1},
			{"streamed_bytes", "103", "", 0},
		}},
		{name: "query error", major: 18, wantErr: true},
		{name: "scan error", major: 18, rows: valid().AddRow(102, "initializing", nil, "invalid", 0, 0), wantErr: true},
		{name: "iteration error", major: 18, rows: valid().AddRow(102, "initializing", nil, 0, 0, 0).RowError(1, errors.New("iteration failed")), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if tc.major >= 13 {
				query := mock.ExpectQuery(statProgressBasebackupQuery)
				if tc.rows == nil {
					query.WillReturnError(errors.New("query failed"))
				} else {
					query.WillReturnRows(tc.rows).RowsWillBeClosed()
				}
			}
			inst := &instance{db: db, version: semver.Version{Major: tc.major}}
			ch := make(chan prometheus.Metric, 16)
			err = (&PGStatProgressBasebackupCollector{}).Update(context.Background(), inst, ch)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Update error = %v, want error %t", err, tc.wantErr)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
			if len(ch) != len(tc.want) {
				t.Fatalf("got %d metrics, want %d", len(ch), len(tc.want))
			}
			for _, w := range tc.want {
				m := <-ch
				labels := labelMap{"pid": w.pid}
				if w.phase != "" {
					labels["phase"] = w.phase
				}
				want := MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: w.value}
				if !strings.Contains(m.Desc().String(), `fqName: "pg_stat_progress_basebackup_`+w.name+`"`) || !reflect.DeepEqual(readMetric(m), want) {
					t.Errorf("got %v %+v, want %s %+v", m.Desc(), readMetric(m), w.name, want)
				}
			}
		})
	}
}
