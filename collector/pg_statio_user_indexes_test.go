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
	"fmt"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

var statioUserIndexesColumns = []string{
	"datname",
	"schemaname",
	"relname",
	"indexrelname",
	"idx_blks_read",
	"idx_blks_hit",
}

func newStatioUserIndexesTestCollector(t *testing.T, inst *instance, discovery bool) prometheus.Collector {
	t.Helper()
	c, err := NewPGStatioUserIndexesCollector(collectorConfig{databaseDiscoveryEnabled: discovery})
	if err != nil {
		t.Fatal(err)
	}
	return asPrometheusCollector(c, inst)
}

func TestPgStatioUserIndexesCollector(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
			AddRow("postgres", "public", "pgtest_accounts", "pgtest_accounts_pkey", 8, 9).
			AddRow("app", "sales", "orders", "orders_customer_idx", 18, 19))
		if err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, true), openTestdata(t, "statio_user_indexes/rows_discovery.prom")); err != nil {
			t.Error(err)
		}
	})
	t.Run("no rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns))
		if err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, true), openTestdata(t, "statio_user_indexes/empty.prom")); err != nil {
			t.Error(err)
		}
	})
}

func TestPgStatioUserIndexesCollectorNull(t *testing.T) {
	inst, mock := newMockInstance(t, "16.0.0")
	mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
		AddRow("postgres", nil, nil, nil, nil, nil))
	if err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, true), openTestdata(t, "statio_user_indexes/nulls_discovery.prom")); err != nil {
		t.Error(err)
	}
}

// TestPgStatioUserIndexesCollectorOmitsDatnameWithoutDiscovery guards against
// this collector's datname label reappearing for installs that never opted
// into WithDatabaseDiscovery: unlike the discovery case, a single
// unconditional connection can never produce two colliding rows, so adding
// the label there would only be a breaking schema change with no upside.
func TestPgStatioUserIndexesCollectorOmitsDatnameWithoutDiscovery(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
			AddRow("postgres", "public", "pgtest_accounts", "pgtest_accounts_pkey", 8, 9).
			AddRow("app", "sales", "orders", "orders_customer_idx", 18, 19))
		if err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, false), openTestdata(t, "statio_user_indexes/rows.prom")); err != nil {
			t.Error(err)
		}
	})
	t.Run("nulls", func(t *testing.T) {
		inst, mock := newMockInstance(t, "16.0.0")
		mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
			AddRow("postgres", nil, nil, nil, nil, nil))
		if err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, false), openTestdata(t, "statio_user_indexes/nulls.prom")); err != nil {
			t.Error(err)
		}
	})
}

func TestPgStatioUserIndexesCollectorErrors(t *testing.T) {
	for _, test := range []struct {
		name  string
		want  string
		setup func(sqlmock.Sqlmock)
	}{
		{"query error", "query failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserIndexesQuery).WillReturnError(errors.New("query failed"))
		}},
		{"scan error", "Scan error", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
				AddRow("postgres", "public", "pgtest_accounts", "pgtest_accounts_pkey", "not an integer", 9))
		}},
		// Unlike the other labels, a NULL datname must not fall back to "unknown".
		{"null datname", `name "datname": converting NULL to string`, func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
				AddRow(nil, "public", "pgtest_accounts", "pgtest_accounts_pkey", 8, 9))
		}},
		{"iteration error", "iteration failed", func(mock sqlmock.Sqlmock) {
			mock.ExpectQuery(statioUserIndexesQuery).WillReturnRows(sqlmock.NewRows(statioUserIndexesColumns).
				AddRow("postgres", "public", "pgtest_accounts", "pgtest_accounts_pkey", 8, 9).
				AddRow("app", "sales", "orders", "orders_customer_idx", 18, 19).
				RowError(1, errors.New("iteration failed")))
		}},
	} {
		for _, discovery := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, discovery %t", test.name, discovery), func(t *testing.T) {
				inst, mock := newMockInstance(t, "16.0.0")
				test.setup(mock)
				err := testutil.CollectAndCompare(newStatioUserIndexesTestCollector(t, inst, discovery), openTestdata(t, "statio_user_indexes/empty.prom"))
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Errorf("error = %v, want %q", err, test.want)
				}
			})
		}
	}
}
