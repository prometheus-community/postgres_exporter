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
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

const scrapeTimeoutHeader = "X-Prometheus-Scrape-Timeout-Seconds"

const minScrapeTimeout = time.Millisecond

type scrapeTimeouts struct {
	enabled       bool
	offsetSeconds float64
	logger        *slog.Logger
	warned        *atomic.Bool
}

func newScrapeTimeouts(enabled bool, offsetSeconds float64, logger *slog.Logger) scrapeTimeouts {
	return scrapeTimeouts{enabled: enabled, offsetSeconds: offsetSeconds, logger: logger, warned: &atomic.Bool{}}
}

func (s scrapeTimeouts) warnOnce(msg string, args ...any) {
	if s.warned != nil && s.warned.Swap(true) {
		return
	}
	s.logger.Warn(msg, args...)
}

func (s scrapeTimeouts) limit(r *http.Request, collectionTimeout time.Duration) time.Duration {
	if !s.enabled {
		return collectionTimeout
	}
	value := r.Header.Get(scrapeTimeoutHeader)
	if value == "" {
		return collectionTimeout
	}
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 {
		s.warnOnce("Ignoring invalid scrape timeout header", "header", scrapeTimeoutHeader, "value", value)
		return collectionTimeout
	}
	seconds -= s.offsetSeconds
	if seconds >= collectionTimeout.Seconds() {
		return collectionTimeout
	}
	timeout := time.Duration(seconds * float64(time.Second))
	if timeout < minScrapeTimeout {
		s.warnOnce("Ignoring scrape timeout that leaves no time after --timeout-offset", "header", scrapeTimeoutHeader, "value", value, "timeout_offset_seconds", s.offsetSeconds)
		return collectionTimeout
	}
	return timeout
}
