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

//go:build integration

package collector

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

type sleepCollector struct {
	duration time.Duration
}

func (c sleepCollector) Update(ctx context.Context, _ *instance, _ chan<- prometheus.Metric) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(c.duration):
		return nil
	}
}

func TestRuntimeLimitCollectionTimeoutCutsOffNativeCollector(t *testing.T) {
	dsn := os.Getenv("DATA_SOURCE_NAME")
	if dsn == "" {
		t.Skip("DATA_SOURCE_NAME not set")
	}

	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{dsn}
	cfg.CollectionTimeout = time.Minute
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	const slow = "test_slow"
	runtime.postgresCollector.Collectors[slow] = sleepCollector{duration: 3 * time.Second}
	runtime.collectorStates[slow] = true

	collectors, err := runtime.FilteredCollectors([]string{slow, config.CollectorSettings}, nil)
	if err != nil {
		t.Fatalf("FilteredCollectors() error = %v", err)
	}
	registry := prometheus.NewRegistry()
	for _, c := range runtime.LimitCollectionTimeout(collectors, time.Second) {
		registry.MustRegister(c)
	}

	start := time.Now()
	families, err := registry.Gather()
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	if elapsed >= 2500*time.Millisecond {
		t.Fatalf("scrape took %v, want it cut off after about 1s", elapsed)
	}

	success := make(map[string]float64)
	for _, family := range families {
		if family.GetName() != "pg_scrape_collector_success" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "collector" {
					success[label.GetValue()] = metric.GetGauge().GetValue()
				}
			}
		}
	}
	if got, ok := success[slow]; !ok || got != 0 {
		t.Fatalf("pg_scrape_collector_success{collector=%q} = %v (present %t), want 0", slow, got, ok)
	}
	if got, ok := success[config.CollectorSettings]; !ok || got != 1 {
		t.Fatalf("pg_scrape_collector_success{collector=%q} = %v (present %t), want 1", config.CollectorSettings, got, ok)
	}
}
