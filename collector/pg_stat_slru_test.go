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
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestPGStatSLRUCollector(t *testing.T) {
	columns := []string{"name", "blks_zeroed", "blks_hit", "blks_read", "blks_written", "blks_exists", "flushes", "truncates", "stats_reset"}
	for _, test := range []struct {
		name    string
		version string
		want    string
		setup   func(sqlmock.Sqlmock)
	}{
		{"rows", "13.0.0", "stat_slru/rows.prom", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns).
				AddRow("Xact", 1, 2, 3, 4, 5, 6, 7, 1700000000.0).
				AddRow("CommitTs", 10, 20, 30, 40, 50, 60, 70, nil))
		}},
		{"PostgreSQL 17 names", "17.0.0", "stat_slru/pg17.prom", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns).
				AddRow("transaction", 1, 2, 3, 4, 5, 6, 7, 1700000000.0))
		}},
		{"nulls", "13.0.0", "stat_slru/nulls.prom", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns).
				AddRow(nil, 1, 2, 3, 4, 5, 6, 7, 1700000000.0).
				AddRow("Subtrans", 1, nil, 1, 1, 1, 1, 1, nil))
		}},
		{"no rows", "13.0.0", "stat_slru/empty.prom", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns))
		}},
		{"before PostgreSQL 13", "12.0.0", "stat_slru/empty.prom", func(sqlmock.Sqlmock) {}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, mock := newMockInstance(t, test.version)
			test.setup(mock)
			if err := testutil.CollectAndCompare(asPrometheusCollector(PGStatSLRUCollector{}, inst), openTestdata(t, test.want)); err != nil {
				t.Error(err)
			}
		})
	}
	for _, test := range []struct {
		name  string
		want  string
		setup func(sqlmock.Sqlmock)
	}{
		{"query error", "query failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnError(errors.New("query failed"))
		}},
		{"scan error", "Scan error", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns).AddRow("Xact", 1, "not an integer", 3, 4, 5, 6, 7, nil))
		}},
		{"iteration error", "iteration failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statSLRUQuery).WillReturnRows(sqlmock.NewRows(columns).AddRow("Xact", 1, 2, 3, 4, 5, 6, 7, nil).RowError(0, errors.New("iteration failed")))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, mock := newMockInstance(t, "13.0.0")
			test.setup(mock)
			err := testutil.CollectAndCompare(asPrometheusCollector(PGStatSLRUCollector{}, inst), openTestdata(t, "stat_slru/empty.prom"))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}
