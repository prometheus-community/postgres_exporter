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

var statioUserTablesColumns = []string{
	"datname",
	"schemaname",
	"relname",
	"heap_blks_read",
	"heap_blks_hit",
	"idx_blks_read",
	"idx_blks_hit",
	"toast_blks_read",
	"toast_blks_hit",
	"tidx_blks_read",
	"tidx_blks_hit",
}

func TestPGStatIOUserTablesCollector(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserTablesQuery).WillReturnRows(sqlmock.NewRows(statioUserTablesColumns).
			AddRow("postgres", "public", "a_table", 1, 2, 3, 4, 5, 6, 7, 8).
			AddRow("app", "sales", "orders", 11, 12, 13, 14, 15, 16, 17, 18))
		if err := testutil.CollectAndCompare(asPrometheusCollector(PGStatIOUserTablesCollector{}, inst), openTestdata(t, "statio_user_tables/rows.prom")); err != nil {
			t.Error(err)
		}
	})
	t.Run("no rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserTablesQuery).WillReturnRows(sqlmock.NewRows(statioUserTablesColumns))
		if err := testutil.CollectAndCompare(asPrometheusCollector(PGStatIOUserTablesCollector{}, inst), openTestdata(t, "statio_user_tables/empty.prom")); err != nil {
			t.Error(err)
		}
	})
}

func TestPGStatIOUserTablesCollectorNullValues(t *testing.T) {
	inst, mock := newMockInstance(t, "16.0.0")
	mock.ExpectQuery(statioUserTablesQuery).WillReturnRows(sqlmock.NewRows(statioUserTablesColumns).
		AddRow(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
	if err := testutil.CollectAndCompare(asPrometheusCollector(PGStatIOUserTablesCollector{}, inst), openTestdata(t, "statio_user_tables/nulls.prom")); err != nil {
		t.Error(err)
	}
}

func TestPGStatIOUserTablesCollectorErrors(t *testing.T) {
	for _, test := range []struct {
		name  string
		want  string
		setup func(sqlmock.Sqlmock)
	}{
		{"query error", "query failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserTablesQuery).WillReturnError(errors.New("query failed"))
		}},
		{"scan error", "Scan error", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserTablesQuery).WillReturnRows(sqlmock.NewRows(statioUserTablesColumns).
				AddRow("postgres", "public", "a_table", "not an integer", 2, 3, 4, 5, 6, 7, 8))
		}},
		{"iteration error", "iteration failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserTablesQuery).WillReturnRows(sqlmock.NewRows(statioUserTablesColumns).
				AddRow("postgres", "public", "a_table", 1, 2, 3, 4, 5, 6, 7, 8).
				AddRow("app", "sales", "orders", 11, 12, 13, 14, 15, 16, 17, 18).
				RowError(1, errors.New("iteration failed")))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, mock := newMockInstance(t, "16.0.0")
			test.setup(mock)
			err := testutil.CollectAndCompare(asPrometheusCollector(PGStatIOUserTablesCollector{}, inst), openTestdata(t, "statio_user_tables/empty.prom"))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
}
