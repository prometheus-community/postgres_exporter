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
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const exporterSubsystem = "exporter"

var (
	scrapeStatusDurationDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, exporterSubsystem, "last_scrape_duration_seconds"),
		"Duration of the last scrape of metrics from PostgreSQL.",
		nil,
		nil,
	)
	scrapeStatusTotalDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, exporterSubsystem, "scrapes_total"),
		"Total number of times PostgreSQL was scraped for metrics.",
		nil,
		nil,
	)
	scrapeStatusErrorDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, exporterSubsystem, "last_scrape_error"),
		"Whether the last scrape of metrics from PostgreSQL resulted in an error (1 for error, 0 for success).",
		nil,
		nil,
	)
	scrapeStatusUpDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "", "up"),
		"Whether the last scrape of metrics from PostgreSQL was able to connect to the server (1 for yes, 0 for no).",
		nil,
		nil,
	)
)

// scrapeStatus tracks and emits scrape-level status metrics (pg_up and
// pg_exporter_*). It is safe for concurrent scrapes and shared across
// filtered copies of a collector so scrapes_total remains monotonic.
type scrapeStatus struct {
	totalScrapes atomic.Uint64
}

func (s *scrapeStatus) describe(ch chan<- *prometheus.Desc) {
	ch <- scrapeStatusDurationDesc
	ch <- scrapeStatusTotalDesc
	ch <- scrapeStatusErrorDesc
	ch <- scrapeStatusUpDesc
}

func (s *scrapeStatus) collect(ch chan<- prometheus.Metric, duration time.Duration, up, scrapeErr bool) {
	total := s.totalScrapes.Add(1)
	var upVal, errVal float64
	if up {
		upVal = 1
	}
	if scrapeErr {
		errVal = 1
	}
	ch <- prometheus.MustNewConstMetric(scrapeStatusDurationDesc, prometheus.GaugeValue, duration.Seconds())
	ch <- prometheus.MustNewConstMetric(scrapeStatusTotalDesc, prometheus.CounterValue, float64(total))
	ch <- prometheus.MustNewConstMetric(scrapeStatusErrorDesc, prometheus.GaugeValue, errVal)
	ch <- prometheus.MustNewConstMetric(scrapeStatusUpDesc, prometheus.GaugeValue, upVal)
}

// Describe implements prometheus.Collector for a runtime without a configured data source.
func (s *scrapeStatus) Describe(ch chan<- *prometheus.Desc) {
	s.describe(ch)
}

// Collect implements prometheus.Collector for a runtime without a configured data source.
func (s *scrapeStatus) Collect(ch chan<- prometheus.Metric) {
	begin := time.Now()
	s.collect(ch, time.Since(begin), false, false)
}
