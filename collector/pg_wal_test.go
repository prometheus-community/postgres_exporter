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
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/blang/semver/v4"
	"github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestPgWALCollector(t *testing.T) {
	const segments = `
# HELP pg_wal_segments Number of WAL segments
# TYPE pg_wal_segments gauge
pg_wal_segments 47
# HELP pg_wal_size_bytes Total size of WAL segments
# TYPE pg_wal_size_bytes gauge
pg_wal_size_bytes 788529152
`
	const position = `
# HELP pg_wal_current_lsn_bytes Current WAL position in bytes from 0/0
# TYPE pg_wal_current_lsn_bytes gauge
pg_wal_current_lsn_bytes 1024
`
	for _, tc := range []struct {
		name     string
		count    int64
		size     any
		lsn      any
		isAurora bool
		want     string
	}{
		{"with position", 47, 788529152, 1024.0, false, segments + position},
		{"null position", 47, 788529152, nil, false, segments},
		{"Aurora reader", 47, 788529152, nil, true, segments},
		{"zero segments", 0, nil, 1024.0, false, position + `
# HELP pg_wal_segments Number of WAL segments
# TYPE pg_wal_segments gauge
pg_wal_segments 0
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			inst := &instance{db: db, version: semver.MustParse("10.0.0"), isAurora: tc.isAurora}
			rows := sqlmock.NewRows([]string{"segments", "size", "current_lsn_bytes"}).
				AddRow(tc.count, tc.size, tc.lsn)
			mock.ExpectQuery(sanitizeQuery(pgWALQuery)).WithArgs(tc.isAurora).WillReturnRows(rows)

			collector := collectFunc(func(ch chan<- prometheus.Metric) {
				if err := (PGWALCollector{}).Update(context.Background(), inst, ch); err != nil {
					t.Error(err)
				}
			})
			if err := testutil.CollectAndCompare(collector, strings.NewReader(tc.want)); err != nil {
				t.Error(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestPgWALCollectorBefore10(t *testing.T) {
	inst := &instance{version: semver.MustParse("9.6.0")}
	if err := (PGWALCollector{}).Update(context.Background(), inst, nil); err != ErrNoData {
		t.Fatalf("got %v, want ErrNoData", err)
	}
}

func TestPgWALCollectorErrors(t *testing.T) {
	notSupported := &pq.Error{Code: "0A000", Message: "pg_ls_waldir() is currently not supported for Aurora"}
	permissionDenied := &pq.Error{Code: "42501", Message: "permission denied for function pg_ls_waldir"}

	for _, tc := range []struct {
		name     string
		isAurora bool
		err      error
		wantErr  error
	}{
		{name: "Aurora rejects pg_ls_waldir", isAurora: true, err: notSupported, wantErr: ErrNoData},
		{name: "not supported outside Aurora", isAurora: false, err: notSupported, wantErr: notSupported},
		{name: "other errors on Aurora", isAurora: true, err: permissionDenied, wantErr: permissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("Error opening a stub db connection: %s", err)
			}
			defer db.Close()

			inst := &instance{db: db, version: semver.MustParse("14.0.0"), isAurora: tc.isAurora}
			mock.ExpectQuery(sanitizeQuery(pgWALQuery)).WithArgs(tc.isAurora).WillReturnError(tc.err)

			ch := make(chan prometheus.Metric, 3)
			err = PGWALCollector{}.Update(context.Background(), inst, ch)
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("PGWALCollector.Update returned %v, want %v", err, tc.wantErr)
			}
			if len(ch) != 0 {
				t.Errorf("Expected no metrics, got %d", len(ch))
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("there were unfulfilled exceptions: %s", err)
			}
		})
	}
}
