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
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/blang/semver/v4"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/smartystreets/goconvey/convey"
)

var (
	statUserTablesBaseColumns = []string{
		"current_database() datname",
		"schemaname",
		"relname",
		"seq_scan",
		"seq_tup_read",
		"idx_scan",
		"idx_tup_fetch",
		"n_tup_ins",
		"n_tup_upd",
		"n_tup_del",
		"n_tup_hot_upd",
		"n_live_tup",
		"n_dead_tup",
		"n_mod_since_analyze",
		"COALESCE(last_vacuum, '1970-01-01Z') as last_vacuum",
		"COALESCE(last_autovacuum, '1970-01-01Z') as last_autovacuum",
		"COALESCE(last_analyze, '1970-01-01Z') as last_analyze",
		"COALESCE(last_autoanalyze, '1970-01-01Z') as last_autoanalyze",
		"vacuum_count",
		"autovacuum_count",
		"analyze_count",
		"autoanalyze_count",
		"pg_indexes_size(relid) as indexes_size",
		"pg_table_size(relid) as table_size",
	}

	statUserTablesPG18Columns = append(append([]string(nil), statUserTablesBaseColumns...),
		"total_vacuum_time",
		"total_autovacuum_time",
		"total_analyze_time",
		"total_autoanalyze_time",
	)

	statUserTablesMockColumns = []string{
		"datname",
		"schemaname",
		"relname",
		"seq_scan",
		"seq_tup_read",
		"idx_scan",
		"idx_tup_fetch",
		"n_tup_ins",
		"n_tup_upd",
		"n_tup_del",
		"n_tup_hot_upd",
		"n_live_tup",
		"n_dead_tup",
		"n_mod_since_analyze",
		"last_vacuum",
		"last_autovacuum",
		"last_analyze",
		"last_autoanalyze",
		"vacuum_count",
		"autovacuum_count",
		"analyze_count",
		"autoanalyze_count",
		"index_size",
		"table_size",
	}

	statUserTablesPG18MockColumns = append(append([]string(nil), statUserTablesMockColumns...),
		"total_vacuum_time",
		"total_autovacuum_time",
		"total_analyze_time",
		"total_autoanalyze_time",
	)
)

type statUserTablesExpectedMetric struct {
	desc   *prometheus.Desc
	result MetricResult
}

func assertStatUserTablesMetrics(t *testing.T, ch <-chan prometheus.Metric, expected []statUserTablesExpectedMetric) {
	t.Helper()
	convey.Convey("Metrics comparison", t, func() {
		for _, expect := range expected {
			metric, ok := <-ch
			convey.So(ok, convey.ShouldBeTrue)
			convey.So(metric.Desc().String(), convey.ShouldEqual, expect.desc.String())
			convey.So(readMetric(metric), convey.ShouldResemble, expect.result)
		}
		_, ok := <-ch
		convey.So(ok, convey.ShouldBeFalse)
	})
}

func statUserTablesBaseExpected(labels labelMap) []statUserTablesExpectedMetric {
	return []statUserTablesExpectedMetric{
		{statUserTablesSeqScan, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 1}},
		{statUserTablesSeqTupRead, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 2}},
		{statUserTablesIdxScan, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 3}},
		{statUserTablesIdxTupFetch, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 4}},
		{statUserTablesNTupIns, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 5}},
		{statUserTablesNTupUpd, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 6}},
		{statUserTablesNTupDel, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 7}},
		{statUserTablesNTupHotUpd, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 8}},
		{statUserTablesNLiveTup, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 9}},
		{statUserTablesNDeadTup, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 10}},
		{statUserTablesNModSinceAnalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesLastVacuum, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 1685664000}},
		{statUserTablesLastAutovacuum, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 1685750400}},
		{statUserTablesLastAnalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 1685836800}},
		{statUserTablesLastAutoanalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 1685923200}},
		{statUserTablesVacuumCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 11}},
		{statUserTablesAutovacuumCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 12}},
		{statUserTablesAnalyzeCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 13}},
		{statUserTablesAutoanalyzeCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 14}},
		{statUserIndexSize, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 15}},
		{statUserTableSize, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 16}},
	}
}

func statUserTablesZeroExpected(labels labelMap) []statUserTablesExpectedMetric {
	return []statUserTablesExpectedMetric{
		{statUserTablesSeqScan, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesSeqTupRead, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesIdxScan, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesIdxTupFetch, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesNTupIns, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesNTupUpd, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesNTupDel, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesNTupHotUpd, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesNLiveTup, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesNDeadTup, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesNModSinceAnalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesLastVacuum, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesLastAutovacuum, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesLastAnalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesLastAutoanalyze, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTablesVacuumCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesAutovacuumCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesAnalyzeCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserTablesAutoanalyzeCount, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		{statUserIndexSize, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
		{statUserTableSize, MetricResult{labels: labels, metricType: dto.MetricType_GAUGE, value: 0}},
	}
}

func TestPGStatUserTablesCollector(t *testing.T) {
	lastVacuumTime, err := time.Parse("2006-01-02Z", "2023-06-02Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAutoVacuumTime, err := time.Parse("2006-01-02Z", "2023-06-03Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAnalyzeTime, err := time.Parse("2006-01-02Z", "2023-06-04Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAutoAnalyzeTime, err := time.Parse("2006-01-02Z", "2023-06-05Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}

	for _, version := range []string{"", "17.6.0"} {
		name := version
		if name == "" {
			name = "unset"
		}
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("Error opening a stub db connection: %s", err)
			}
			defer db.Close()

			inst := &instance{db: db}
			if version != "" {
				inst.version = semver.MustParse(version)
			}

			rows := sqlmock.NewRows(statUserTablesMockColumns).
				AddRow("postgres",
					"public",
					"a_table",
					1,
					2,
					3,
					4,
					5,
					6,
					7,
					8,
					9,
					10,
					0,
					lastVacuumTime,
					lastAutoVacuumTime,
					lastAnalyzeTime,
					lastAutoAnalyzeTime,
					11,
					12,
					13,
					14,
					15,
					16)
			mock.ExpectQuery(sanitizeQuery(statUserTablesQuery(statUserTablesBaseColumns))).WillReturnRows(rows)
			ch := make(chan prometheus.Metric)
			go func() {
				defer close(ch)
				c := PGStatUserTablesCollector{}

				if err := c.Update(context.Background(), inst, ch); err != nil {
					t.Errorf("Error calling PGStatUserTablesCollector.Update: %s", err)
				}
			}()

			labels := labelMap{"datname": "postgres", "schemaname": "public", "relname": "a_table"}
			assertStatUserTablesMetrics(t, ch, statUserTablesBaseExpected(labels))
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("there were unfulfilled exceptions: %s", err)
			}
		})
	}
}

func TestPGStatUserTablesCollectorNullValues(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("Error opening a stub db connection: %s", err)
	}
	defer db.Close()

	inst := &instance{db: db}

	rows := sqlmock.NewRows(statUserTablesMockColumns).
		AddRow("postgres",
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil,
			nil)
	mock.ExpectQuery(sanitizeQuery(statUserTablesQuery(statUserTablesBaseColumns))).WillReturnRows(rows)
	ch := make(chan prometheus.Metric)
	go func() {
		defer close(ch)
		c := PGStatUserTablesCollector{}

		if err := c.Update(context.Background(), inst, ch); err != nil {
			t.Errorf("Error calling PGStatUserTablesCollector.Update: %s", err)
		}
	}()

	labels := labelMap{"datname": "postgres", "schemaname": "unknown", "relname": "unknown"}
	assertStatUserTablesMetrics(t, ch, statUserTablesZeroExpected(labels))
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled exceptions: %s", err)
	}
}

func TestPGStatUserTablesCollectorPG18(t *testing.T) {
	lastVacuumTime, err := time.Parse("2006-01-02Z", "2023-06-02Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAutoVacuumTime, err := time.Parse("2006-01-02Z", "2023-06-03Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAnalyzeTime, err := time.Parse("2006-01-02Z", "2023-06-04Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}
	lastAutoAnalyzeTime, err := time.Parse("2006-01-02Z", "2023-06-05Z")
	if err != nil {
		t.Fatalf("Error parsing vacuum time: %s", err)
	}

	for _, version := range []string{"18.0.0", "18.1.0"} {
		t.Run(version, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("Error opening a stub db connection: %s", err)
			}
			defer db.Close()

			inst := &instance{db: db, version: semver.MustParse(version)}

			rows := sqlmock.NewRows(statUserTablesPG18MockColumns).
				AddRow("postgres",
					"public",
					"a_table",
					1,
					2,
					3,
					4,
					5,
					6,
					7,
					8,
					9,
					10,
					0,
					lastVacuumTime,
					lastAutoVacuumTime,
					lastAnalyzeTime,
					lastAutoAnalyzeTime,
					11,
					12,
					13,
					14,
					15,
					16,
					1234.5,
					2500.0,
					33.0,
					0.0,
				)
			mock.ExpectQuery(sanitizeQuery(statUserTablesQuery(statUserTablesPG18Columns))).WillReturnRows(rows)

			ch := make(chan prometheus.Metric)
			go func() {
				defer close(ch)
				c := PGStatUserTablesCollector{}
				if err := c.Update(context.Background(), inst, ch); err != nil {
					t.Errorf("Error calling PGStatUserTablesCollector.Update: %s", err)
				}
			}()

			labels := labelMap{"datname": "postgres", "schemaname": "public", "relname": "a_table"}
			expected := append(statUserTablesBaseExpected(labels),
				statUserTablesExpectedMetric{statUserTablesTotalVacuumTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 1.2345}},
				statUserTablesExpectedMetric{statUserTablesTotalAutovacuumTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 2.5}},
				statUserTablesExpectedMetric{statUserTablesTotalAnalyzeTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0.033}},
				statUserTablesExpectedMetric{statUserTablesTotalAutoanalyzeTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
			)

			assertStatUserTablesMetrics(t, ch, expected)
			for _, tc := range []struct {
				desc     *prometheus.Desc
				wantName string
			}{
				{statUserTablesTotalVacuumTime, `"pg_stat_user_tables_vacuum_time_seconds_total"`},
				{statUserTablesTotalAutovacuumTime, `"pg_stat_user_tables_autovacuum_time_seconds_total"`},
				{statUserTablesTotalAnalyzeTime, `"pg_stat_user_tables_analyze_time_seconds_total"`},
				{statUserTablesTotalAutoanalyzeTime, `"pg_stat_user_tables_autoanalyze_time_seconds_total"`},
			} {
				if !strings.Contains(tc.desc.String(), "fqName: "+tc.wantName) {
					t.Errorf("desc %s does not contain fqName %s", tc.desc.String(), tc.wantName)
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("there were unfulfilled exceptions: %s", err)
			}
		})
	}
}

func TestPGStatUserTablesCollectorPG18NullValues(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("Error opening a stub db connection: %s", err)
	}
	defer db.Close()

	inst := &instance{db: db, version: semver.MustParse("18.0.0")}

	rows := sqlmock.NewRows(statUserTablesPG18MockColumns).
		AddRow("postgres",
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
		)
	mock.ExpectQuery(sanitizeQuery(statUserTablesQuery(statUserTablesPG18Columns))).WillReturnRows(rows)

	ch := make(chan prometheus.Metric)
	go func() {
		defer close(ch)
		c := PGStatUserTablesCollector{}
		if err := c.Update(context.Background(), inst, ch); err != nil {
			t.Errorf("Error calling PGStatUserTablesCollector.Update: %s", err)
		}
	}()

	labels := labelMap{"datname": "postgres", "schemaname": "unknown", "relname": "unknown"}
	expected := append(statUserTablesZeroExpected(labels),
		statUserTablesExpectedMetric{statUserTablesTotalVacuumTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		statUserTablesExpectedMetric{statUserTablesTotalAutovacuumTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		statUserTablesExpectedMetric{statUserTablesTotalAnalyzeTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
		statUserTablesExpectedMetric{statUserTablesTotalAutoanalyzeTime, MetricResult{labels: labels, metricType: dto.MetricType_COUNTER, value: 0}},
	)

	assertStatUserTablesMetrics(t, ch, expected)
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Errorf("there were unfulfilled exceptions: %s", err)
	}
}

func TestPGStatUserTablesCollectorRowsError(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("Error opening a stub db connection: %s", err)
	}
	defer db.Close()

	inst := &instance{db: db, version: semver.MustParse("18.0.0")}
	expectedRowErr := errors.New("test row error")

	rows := sqlmock.NewRows(statUserTablesPG18MockColumns).
		AddRow("postgres",
			"public", "a_table", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 0,
			nil, nil, nil, nil, 11, 12, 13, 14, 15, 16, 1.0, 2.0, 3.0, 4.0,
		).RowError(0, expectedRowErr)
	mock.ExpectQuery(sanitizeQuery(statUserTablesQuery(statUserTablesPG18Columns))).WillReturnRows(rows)

	convey.Convey("When rows iteration fails", t, func() {
		ch := make(chan prometheus.Metric, 1)
		defer close(ch)

		c := PGStatUserTablesCollector{}
		err := c.Update(context.Background(), inst, ch)

		convey.So(err, convey.ShouldBeError, expectedRowErr)
		convey.So(ch, convey.ShouldBeEmpty)
		convey.So(mock.ExpectationsWereMet(), convey.ShouldBeNil)
	})
}
