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
	"database/sql/driver"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/promslog"
)

func TestPGStatDatabaseCollector(t *testing.T) {
	columns := []string{
		"datid", "datname", "numbackends", "xact_commit", "xact_rollback", "blks_read", "blks_hit",
		"tup_returned", "tup_fetched", "tup_inserted", "tup_updated", "tup_deleted",
		"conflicts", "temp_files", "temp_bytes", "deadlocks", "blk_read_time", "blk_write_time",
		"stats_reset", "active_time",
	}
	alpha := []driver.Value{
		"1", "alpha", 11, 12, 13, 14, int64(3275602074),
		16, 17, 18, 19, int64(2725688749),
		21, 22, 23, 24, 25.25, 26.75,
		time.Unix(1685059842, 811320000), 1250,
	}
	// A NULL reset omits the timestamp gauge. A reset at the Unix epoch emits it with value zero.
	beta := []driver.Value{
		"2", "beta", 31, 32, 33, 34, 35,
		36, 37, 38, 39, 40,
		41, 42, 43, 44, 45.25, 46.75,
		nil, 3200,
	}
	epoch := []driver.Value{
		"3", "epoch", 51, 52, 53, 54, 55,
		56, 57, 58, 59, 60,
		61, 62, 63, 64, 65.25, 66.75,
		time.Unix(0, 0), 7800,
	}

	c := &PGStatDatabaseCollector{log: promslog.NewNopLogger()}
	for _, test := range []struct {
		version string
		columns []string
	}{
		{"13.0.0", columns[:len(columns)-1]}, // active_time was added in PostgreSQL 14.
		{"14.0.0", columns},
	} {
		t.Run(test.version, func(t *testing.T) {
			inst, mock := newMockInstance(t, test.version)
			n := len(test.columns)
			rows := sqlmock.NewRows(test.columns).
				AddRow(alpha[:n]...).
				AddRow(make([]driver.Value, n)...).
				AddRow(beta[:n]...).
				AddRow(epoch[:n]...)
			mock.ExpectQuery(statDatabaseQuery(test.columns)).WillReturnRows(rows)
			var want io.Reader = openTestdata(t, "stat_database/rows.prom")
			if slices.Contains(test.columns, "active_time") {
				want = io.MultiReader(want, openTestdata(t, "stat_database/active_time.prom"))
			}
			if err := testutil.CollectAndCompare(asPrometheusCollector(c, inst), want); err != nil {
				t.Error(err)
			}
		})
	}

	query := statDatabaseQuery(columns)
	t.Run("no rows", func(t *testing.T) {
		inst, mock := newMockInstance(t, "14.0.0")
		mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows(columns))
		if err := testutil.CollectAndCompare(asPrometheusCollector(c, inst), openTestdata(t, "stat_database/empty.prom")); err != nil {
			t.Error(err)
		}
	})
	for i, column := range columns {
		if column == "stats_reset" {
			continue
		}
		t.Run("null "+column, func(t *testing.T) {
			inst, mock := newMockInstance(t, "14.0.0")
			row := slices.Clone(alpha)
			row[i] = nil
			mock.ExpectQuery(query).WillReturnRows(sqlmock.NewRows(columns).AddRow(row...))
			if err := testutil.CollectAndCompare(asPrometheusCollector(c, inst), openTestdata(t, "stat_database/empty.prom")); err != nil {
				t.Error(err)
			}
		})
	}

	for _, test := range []struct {
		name  string
		want  string
		setup func(*sqlmock.ExpectedQuery)
	}{
		{"query error", "query failed", func(q *sqlmock.ExpectedQuery) {
			q.WillReturnError(errors.New("query failed"))
		}},
		{"scan error", "Scan error", func(q *sqlmock.ExpectedQuery) {
			row := slices.Clone(alpha)
			row[2] = "not an integer" // numbackends
			q.WillReturnRows(sqlmock.NewRows(columns).AddRow(row...))
		}},
		{"iteration error", "iteration failed", func(q *sqlmock.ExpectedQuery) {
			q.WillReturnRows(sqlmock.NewRows(columns).AddRow(alpha...).RowError(0, errors.New("iteration failed")))
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, mock := newMockInstance(t, "14.0.0")
			test.setup(mock.ExpectQuery(query))
			// Gather also lets us check that a failure on the first row emits no metrics.
			registry := prometheus.NewRegistry()
			registry.MustRegister(asPrometheusCollector(c, inst))
			families, err := registry.Gather()
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Errorf("error = %v, want %q", err, test.want)
			}
			if len(families) != 0 {
				t.Errorf("got %d metric families on error, want none", len(families))
			}
		})
	}
}
