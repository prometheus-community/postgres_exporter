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
	"database/sql/driver"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

const (
	statStatementsInfoDeallocExposition = `
# HELP pg_stat_statements_info_dealloc_total Number of times pg_stat_statements evicted its least-executed entries because more distinct statements than pg_stat_statements.max were observed. Each time can evict many entries.
# TYPE pg_stat_statements_info_dealloc_total counter
pg_stat_statements_info_dealloc_total 51
`
	statStatementsInfoStatsResetExposition = `
# HELP pg_stat_statements_info_stats_reset_timestamp_seconds Unix timestamp in seconds at which all statistics in pg_stat_statements were last reset
# TYPE pg_stat_statements_info_stats_reset_timestamp_seconds gauge
pg_stat_statements_info_stats_reset_timestamp_seconds 1.7e+09
`
)

func expectStatStatementsInfoExists(mock sqlmock.Sqlmock, exists bool) {
	mock.ExpectQuery(sanitizeQuery(statStatementsInfoExistsQuery)).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(exists))
}

func TestPGStatStatementsInfoCollector(t *testing.T) {
	tests := []struct {
		name string
		row  []driver.Value
		want string
	}{
		{
			name: "all values",
			row:  []driver.Value{int64(51), 1700000000.0},
			want: statStatementsInfoDeallocExposition + statStatementsInfoStatsResetExposition,
		},
		{
			name: "NULL reset time",
			row:  []driver.Value{int64(51), nil},
			want: statStatementsInfoDeallocExposition,
		},
		{
			name: "NULL dealloc",
			row:  []driver.Value{nil, 1700000000.0},
			want: statStatementsInfoStatsResetExposition,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("Error opening a stub db connection: %s", err)
			}
			defer db.Close()

			expectStatStatementsInfoExists(mock, true)
			mock.ExpectQuery(sanitizeQuery(statStatementsInfoQuery)).
				WillReturnRows(sqlmock.NewRows([]string{"dealloc", "stats_reset"}).AddRow(test.row...))

			var updateErr error
			collect := collectFunc(func(ch chan<- prometheus.Metric) {
				updateErr = PGStatStatementsInfoCollector{}.Update(context.Background(), &instance{db: db}, ch)
			})
			if err := testutil.CollectAndCompare(collect, strings.NewReader(test.want)); err != nil {
				t.Error(err)
			}
			if updateErr != nil {
				t.Errorf("Update() error = %v", updateErr)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("there were unfulfilled expectations: %s", err)
			}
		})
	}
}

func TestPGStatStatementsInfoCollectorErrors(t *testing.T) {
	queryErr := errors.New("query failed")
	tests := []struct {
		name    string
		expect  func(mock sqlmock.Sqlmock)
		wantErr error
	}{
		{
			name:    "view does not exist",
			expect:  func(mock sqlmock.Sqlmock) { expectStatStatementsInfoExists(mock, false) },
			wantErr: ErrNoData,
		},
		{
			name: "existence check fails",
			expect: func(mock sqlmock.Sqlmock) {
				mock.ExpectQuery(sanitizeQuery(statStatementsInfoExistsQuery)).WillReturnError(queryErr)
			},
			wantErr: queryErr,
		},
		{
			name: "query fails",
			expect: func(mock sqlmock.Sqlmock) {
				expectStatStatementsInfoExists(mock, true)
				mock.ExpectQuery(sanitizeQuery(statStatementsInfoQuery)).WillReturnError(queryErr)
			},
			wantErr: queryErr,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("Error opening a stub db connection: %s", err)
			}
			defer db.Close()
			test.expect(mock)

			ch := make(chan prometheus.Metric, 2)
			if err := (PGStatStatementsInfoCollector{}).Update(context.Background(), &instance{db: db}, ch); !errors.Is(err, test.wantErr) {
				t.Errorf("Update() error = %v, want %v", err, test.wantErr)
			}
			if len(ch) != 0 {
				t.Errorf("got %d metrics, want none", len(ch))
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("there were unfulfilled expectations: %s", err)
			}
		})
	}
}
