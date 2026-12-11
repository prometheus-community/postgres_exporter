// Copyright 2023 The Prometheus Authors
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

func TestPGLocksCollector(t *testing.T) {
	columns := []string{"datname", "mode", "count"}
	t.Run("rows and nulls", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(pgLocksQuery).WillReturnRows(sqlmock.NewRows(columns).
			AddRow("alpha", "sharelock", 3).
			AddRow("beta", "exclusivelock", 7).
			AddRow(nil, "sharelock", 8).
			AddRow("gamma", nil, 9).
			AddRow("delta", "rowsharelock", nil))
		if err := testutil.CollectAndCompare(asPrometheusCollector(PGLocksCollector{}, inst), openTestdata(t, "locks/rows.prom")); err != nil {
			t.Error(err)
		}
	})
	t.Run("no rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(pgLocksQuery).WillReturnRows(sqlmock.NewRows(columns))
		if err := testutil.CollectAndCompare(asPrometheusCollector(PGLocksCollector{}, inst), openTestdata(t, "locks/empty.prom")); err != nil {
			t.Error(err)
		}
	})
	for _, test := range []struct {
		name  string
		want  string
		setup func(sqlmock.Sqlmock)
	}{
		{"query error", "query failed", func(mock sqlmock.Sqlmock) { mock.ExpectQuery(pgLocksQuery).WillReturnError(errors.New("query failed")) }},
		{"scan error", "Scan error", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(pgLocksQuery).WillReturnRows(sqlmock.NewRows(columns).AddRow("alpha", "sharelock", "not an integer"))
		}},
		{"iteration error", "iteration failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(pgLocksQuery).WillReturnRows(sqlmock.NewRows(columns).AddRow("alpha", "sharelock", 3).RowError(0, errors.New("iteration failed")))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, mock := newMockInstance(t, "16.0.0")
			test.setup(mock)
			err := testutil.CollectAndCompare(asPrometheusCollector(PGLocksCollector{}, inst), openTestdata(t, "locks/empty.prom"))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}
