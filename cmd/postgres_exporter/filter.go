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
	"fmt"
	"net/http"

	"github.com/prometheus-community/postgres_exporter/collector"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// newScrapeHandler serves collectors from a single registry, so that they are
// collected concurrently within a scrape.
func newScrapeHandler(collectors ...prometheus.Collector) (http.Handler, error) {
	registry := prometheus.NewRegistry()
	for _, c := range collectors {
		if err := registry.Register(c); err != nil {
			return nil, err
		}
	}
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{}), nil
}

// serveScrape serves collectors for the current request only.
func serveScrape(w http.ResponseWriter, r *http.Request, collectors ...prometheus.Collector) {
	handler, err := newScrapeHandler(collectors...)
	if err != nil {
		http.Error(w, fmt.Sprintf("could not register collectors: %v", err), http.StatusInternalServerError)
		return
	}
	handler.ServeHTTP(w, r)
}

// writeFilterError reports collect[] or exclude[] parameters that
// collector.Runtime.FilteredCollectors rejected.
func writeFilterError(w http.ResponseWriter, err error) {
	http.Error(w, fmt.Sprintf("invalid collect[]/exclude[] parameters: %v", err), http.StatusBadRequest)
}

func handleMetrics(exporterMetrics prometheus.Collector, runtime *collector.Runtime, timeouts scrapeTimeouts) (http.Handler, error) {
	unfiltered, err := newScrapeHandler(append([]prometheus.Collector{exporterMetrics}, runtime.Collectors()...)...)
	if err != nil {
		return nil, err
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		include, exclude := params["collect[]"], params["exclude[]"]
		timeout := timeouts.limit(r, runtime.CollectionTimeout())
		if len(include) == 0 && len(exclude) == 0 && timeout >= runtime.CollectionTimeout() {
			unfiltered.ServeHTTP(w, r)
			return
		}
		collectors, err := runtime.FilteredCollectors(include, exclude)
		if err != nil {
			writeFilterError(w, err)
			return
		}
		collectors = runtime.LimitCollectionTimeout(collectors, timeout)
		serveScrape(w, r, append([]prometheus.Collector{exporterMetrics}, collectors...)...)
	}), nil
}
