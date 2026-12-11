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
	"os"
	"path/filepath"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/blang/semver/v4"
	"github.com/prometheus/client_golang/prometheus"
)

func newMockInstance(t *testing.T, version string) (*instance, sqlmock.Sqlmock) {
	t.Helper()
	v, err := semver.Parse(version)
	if err != nil {
		t.Fatal(err)
	}
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherEqual))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mock.ExpectClose()
		if err := db.Close(); err != nil {
			t.Errorf("close mock database: %v", err)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("mock expectations: %v", err)
		}
	})
	return &instance{db: db, version: v}, mock
}

type prometheusCollectorAdapter struct {
	collector Collector
	instance  *instance
}

func asPrometheusCollector(c Collector, inst *instance) prometheus.Collector {
	return prometheusCollectorAdapter{collector: c, instance: inst}
}

func (c prometheusCollectorAdapter) Describe(ch chan<- *prometheus.Desc) {}

func (c prometheusCollectorAdapter) Collect(ch chan<- prometheus.Metric) {
	if err := c.collector.Update(context.Background(), c.instance, ch); err != nil {
		ch <- prometheus.NewInvalidMetric(prometheus.NewDesc("collector_update_error", "Collector update error", nil, nil), err)
	}
}

func openTestdata(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
