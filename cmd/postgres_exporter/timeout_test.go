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

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func TestScrapeTimeoutsLimit(t *testing.T) {
	collectionTimeout := time.Minute
	offset := 250 * time.Millisecond
	tests := []struct {
		name     string
		enabled  bool
		offset   time.Duration
		header   string
		expected time.Duration
	}{
		{name: "disabled", enabled: false, offset: offset, header: "10", expected: collectionTimeout},
		{name: "no header", enabled: true, offset: offset, expected: collectionTimeout},
		{name: "invalid header", enabled: true, offset: offset, header: "ten", expected: collectionTimeout},
		{name: "zero", enabled: true, offset: offset, header: "0", expected: collectionTimeout},
		{name: "negative", enabled: true, offset: offset, header: "-5", expected: collectionTimeout},
		{name: "shorter than collection timeout", enabled: true, offset: offset, header: "10", expected: 9750 * time.Millisecond},
		{name: "fractional", enabled: true, offset: 0, header: "1.5", expected: 1500 * time.Millisecond},
		{name: "longer than collection timeout", enabled: true, offset: offset, header: "120", expected: collectionTimeout},
		{name: "twice the offset", enabled: true, offset: offset, header: "0.5", expected: 250 * time.Millisecond},
		{name: "slightly longer than offset", enabled: true, offset: offset, header: "0.26", expected: 130 * time.Millisecond},
		{name: "equal to offset", enabled: true, offset: offset, header: "0.25", expected: 125 * time.Millisecond},
		{name: "shorter than offset", enabled: true, offset: offset, header: "0.1", expected: 50 * time.Millisecond},
		{name: "less than a millisecond", enabled: true, offset: offset, header: "0.0001", expected: time.Millisecond},
		{name: "not a number", enabled: true, offset: offset, header: "NaN", expected: collectionTimeout},
		{name: "infinite", enabled: true, offset: offset, header: "Inf", expected: collectionTimeout},
		{name: "negative infinite", enabled: true, offset: offset, header: "-Inf", expected: collectionTimeout},
		{name: "huge", enabled: true, offset: offset, header: "1e300", expected: collectionTimeout},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			timeouts := scrapeTimeouts{enabled: test.enabled, offset: test.offset, logger: promslog.NewNopLogger()}
			request := httptest.NewRequest("GET", "/metrics", nil)
			if test.header != "" {
				request.Header.Set(scrapeTimeoutHeader, test.header)
			}
			got := timeouts.limit(request, collectionTimeout)
			if diff := got - test.expected; diff < -time.Microsecond || diff > time.Microsecond {
				t.Fatalf("limit() = %v, want %v", got, test.expected)
			}
		})
	}
}

func TestHandleProbeAcceptsUnusualScrapeTimeouts(t *testing.T) {
	authHandler, err := config.NewHandler(prometheus.NewRegistry())
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	handler := handleProbe(promslog.NewNopLogger(), authHandler, config.NewConfigWithDefaults(), scrapeTimeouts{enabled: true, offset: 250 * time.Millisecond, logger: promslog.NewNopLogger()})

	for _, header := range []string{"NaN", "0.25", "0.0001"} {
		t.Run(header, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/probe?target=127.0.0.1:1", nil)
			request.Header.Set(scrapeTimeoutHeader, header)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if got, want := response.Code, http.StatusOK; got != want {
				t.Fatalf("status code = %d, want %d, body: %s", got, want, response.Body.String())
			}
		})
	}
}
