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

package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func TestScrapeTimeoutHeaderIntegration(t *testing.T) {
	dsn := os.Getenv("DATA_SOURCE_NAME")
	if dsn == "" {
		t.Skip("DATA_SOURCE_NAME is not set")
	}

	queriesPath := filepath.Join(t.TempDir(), "queries.yaml")
	queries := `pg_slow_query:
  query: "SELECT 1::float AS value FROM pg_sleep(3)"
  metrics:
    - value:
        usage: "GAUGE"
        description: "Value of a query that takes three seconds"
`
	if err := os.WriteFile(queriesPath, []byte(queries), 0o600); err != nil {
		t.Fatalf("write queries: %v", err)
	}

	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{dsn}
	cfg.UserQueriesPath = queriesPath
	cfg.CollectionTimeout = time.Minute

	enabled := scrapeTimeouts{enabled: true, offset: 250 * time.Millisecond, logger: promslog.NewNopLogger()}
	authHandler, err := config.NewHandler(prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	probeTarget := "/probe?target=" + url.QueryEscape(dsn)

	tests := []struct {
		name       string
		handler    http.Handler
		target     string
		wantCutOff bool
	}{
		{name: "metrics unfiltered", handler: newTestMetricsHandlerWithTimeouts(t, cfg, enabled), target: "/metrics", wantCutOff: true},
		{name: "metrics exclude", handler: newTestMetricsHandlerWithTimeouts(t, cfg, enabled), target: "/metrics?exclude[]=stat_statements", wantCutOff: true},
		{name: "probe", handler: handleProbe(promslog.NewNopLogger(), authHandler, cfg, enabled), target: probeTarget, wantCutOff: true},
		{name: "metrics disabled", handler: newTestMetricsHandler(t, cfg), target: "/metrics"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.target, nil)
			request.Header.Set(scrapeTimeoutHeader, "1.5")
			response := httptest.NewRecorder()

			start := time.Now()
			test.handler.ServeHTTP(response, request)
			elapsed := time.Since(start)

			if response.Code != http.StatusOK {
				t.Fatalf("status code = %d, body: %s", response.Code, response.Body.String())
			}
			hasSlowQuery := strings.Contains(response.Body.String(), "pg_slow_query_value")
			if test.wantCutOff {
				if elapsed >= 2500*time.Millisecond {
					t.Fatalf("scrape took %v, want it cut off after about 1.25s", elapsed)
				}
				if hasSlowQuery {
					t.Fatal("slow query metric present, want it cut off")
				}
				return
			}
			if elapsed < 3*time.Second {
				t.Fatalf("scrape took %v, want it to wait for the 3s query", elapsed)
			}
			if !hasSlowQuery {
				t.Fatal("slow query metric missing")
			}
		})
	}
}
