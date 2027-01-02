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
	"strings"
	"testing"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/promslog"
)

func gatherMetricsByName(t *testing.T, collectors ...prometheus.Collector) map[string]*dto.MetricFamily {
	t.Helper()
	reg := prometheus.NewRegistry()
	for _, c := range collectors {
		if err := reg.Register(c); err != nil {
			t.Fatalf("Register() error = %v", err)
		}
	}
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, f := range families {
		byName[f.GetName()] = f
	}
	return byName
}

func assertScrapeStatusMetrics(t *testing.T, families map[string]*dto.MetricFamily, wantUp, wantErr, wantTotal float64) {
	t.Helper()

	checks := []struct {
		name       string
		metricType dto.MetricType
		help       string
		value      *float64
	}{
		{
			name:       "pg_up",
			metricType: dto.MetricType_GAUGE,
			help:       "Whether the last scrape of metrics from PostgreSQL was able to connect to the server (1 for yes, 0 for no).",
			value:      &wantUp,
		},
		{
			name:       "pg_exporter_last_scrape_error",
			metricType: dto.MetricType_GAUGE,
			help:       "Whether the last scrape of metrics from PostgreSQL resulted in an error (1 for error, 0 for success).",
			value:      &wantErr,
		},
		{
			name:       "pg_exporter_scrapes_total",
			metricType: dto.MetricType_COUNTER,
			help:       "Total number of times PostgreSQL was scraped for metrics.",
			value:      &wantTotal,
		},
		{
			name:       "pg_exporter_last_scrape_duration_seconds",
			metricType: dto.MetricType_GAUGE,
			help:       "Duration of the last scrape of metrics from PostgreSQL.",
		},
	}

	for _, check := range checks {
		f, ok := families[check.name]
		if !ok {
			t.Fatalf("metric %s missing", check.name)
		}
		if got := f.GetType(); got != check.metricType {
			t.Errorf("%s type = %v, want %v", check.name, got, check.metricType)
		}
		if got := f.GetHelp(); got != check.help {
			t.Errorf("%s help = %q, want %q", check.name, got, check.help)
		}
		if len(f.GetMetric()) != 1 {
			t.Fatalf("%s metric count = %d, want 1", check.name, len(f.GetMetric()))
		}
		m := f.GetMetric()[0]
		if len(m.GetLabel()) != 0 {
			t.Errorf("%s labels = %v, want none", check.name, m.GetLabel())
		}
		var got float64
		if check.metricType == dto.MetricType_COUNTER {
			got = m.GetCounter().GetValue()
		} else {
			got = m.GetGauge().GetValue()
		}
		if check.value != nil {
			if got != *check.value {
				t.Errorf("%s = %v, want %v", check.name, got, *check.value)
			}
		} else if got < 0 {
			t.Errorf("%s = %v, want >= 0", check.name, got)
		}
	}
}

func TestPostgresCollectorScrapeStatus(t *testing.T) {
	tests := []struct {
		name         string
		setupErr     error
		collectorErr error
		wantUp       float64
		wantErr      float64
	}{
		{
			name:    "success",
			wantUp:  1,
			wantErr: 0,
		},
		{
			name:     "connection setup error",
			setupErr: errors.New("connection refused"),
			wantUp:   0,
			wantErr:  1,
		},
		{
			name:         "collector error",
			collectorErr: errors.New("query failed"),
			wantUp:       1,
			wantErr:      1,
		},
		{
			name:         "collector ErrNoData is not a scrape error",
			collectorErr: ErrNoData,
			wantUp:       1,
			wantErr:      0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pc, err := NewPostgresCollector(promslog.NewNopLogger(), nil, "postgresql://local", nil)
			if err != nil {
				t.Fatalf("NewPostgresCollector() error = %v", err)
			}
			pc.Collectors = map[string]Collector{
				"fake": fakeCollector{err: tt.collectorErr},
			}
			pc.setupInstance = func(_ context.Context, _ *instance) error {
				return tt.setupErr
			}

			families := gatherMetricsByName(t, pc)
			assertScrapeStatusMetrics(t, families, tt.wantUp, tt.wantErr, 1)
		})
	}
}

func TestPostgresCollectorScrapeStatusFilteringAndCounterSharing(t *testing.T) {
	pc, err := NewPostgresCollector(promslog.NewNopLogger(), nil, "postgresql://local", nil)
	if err != nil {
		t.Fatalf("NewPostgresCollector() error = %v", err)
	}
	pc.Collectors = map[string]Collector{
		"fake": fakeCollector{},
	}
	pc.setupInstance = func(_ context.Context, _ *instance) error {
		return nil
	}

	// Unfiltered scrape increments scrapes_total to 1.
	assertScrapeStatusMetrics(t, gatherMetricsByName(t, pc), 1, 0, 1)

	// Exclude-style filtered copy shares the counter and increments to 2.
	excludeFiltered := pc.withCollectors(map[string]bool{"fake": true}, true)
	assertScrapeStatusMetrics(t, gatherMetricsByName(t, excludeFiltered), 1, 0, 2)

	// Include-style filtered copy omits scrape-status metrics and does not increment.
	includeFiltered := pc.withCollectors(map[string]bool{"fake": true}, false)
	includeFamilies := gatherMetricsByName(t, includeFiltered)
	for _, name := range []string{
		"pg_up",
		"pg_exporter_last_scrape_error",
		"pg_exporter_scrapes_total",
		"pg_exporter_last_scrape_duration_seconds",
	} {
		if _, ok := includeFamilies[name]; ok {
			t.Errorf("metric %s present on include-filtered scrape, want absent", name)
		}
	}

	// Next unfiltered scrape increments to 3 (proving include scrape did not increment).
	assertScrapeStatusMetrics(t, gatherMetricsByName(t, pc), 1, 0, 3)
}

func TestPostgresCollectorDescribeScrapeStatus(t *testing.T) {
	pc, err := NewPostgresCollector(promslog.NewNopLogger(), nil, "postgresql://local", nil)
	if err != nil {
		t.Fatalf("NewPostgresCollector() error = %v", err)
	}

	collectDescs := func(c prometheus.Collector) string {
		ch := make(chan *prometheus.Desc, 16)
		c.Describe(ch)
		close(ch)
		var b strings.Builder
		for d := range ch {
			b.WriteString(d.String())
			b.WriteByte('\n')
		}
		return b.String()
	}

	withStatus := collectDescs(pc)
	for _, name := range []string{
		"pg_up",
		"pg_exporter_last_scrape_error",
		"pg_exporter_scrapes_total",
		"pg_exporter_last_scrape_duration_seconds",
	} {
		if !strings.Contains(withStatus, `"`+name+`"`) {
			t.Errorf("Describe() missing %s:\n%s", name, withStatus)
		}
	}

	withoutStatus := collectDescs(pc.withCollectors(map[string]bool{}, false))
	for _, name := range []string{
		"pg_up",
		"pg_exporter_last_scrape_error",
		"pg_exporter_scrapes_total",
		"pg_exporter_last_scrape_duration_seconds",
	} {
		if strings.Contains(withoutStatus, `"`+name+`"`) {
			t.Errorf("Describe() unexpectedly included %s:\n%s", name, withoutStatus)
		}
	}
}

func TestRuntimeScrapeStatusWithoutDataSource(t *testing.T) {
	validated, err := config.NewConfigWithDefaults().Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	// Unfiltered scrape reports pg_up=0, error=0, scrapes_total=1.
	assertScrapeStatusMetrics(t, gatherMetricsByName(t, runtime.Collectors()...), 0, 0, 1)

	// Exclude-filtered scrape shares the counter and increments to 2.
	excluded, err := runtime.FilteredCollectors(nil, []string{config.CollectorSettings})
	if err != nil {
		t.Fatalf("FilteredCollectors(exclude) error = %v", err)
	}
	assertScrapeStatusMetrics(t, gatherMetricsByName(t, excluded...), 0, 0, 2)
}
