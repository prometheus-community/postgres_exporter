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
	"time"
)

const scrapeTimeoutHeader = "X-Prometheus-Scrape-Timeout-Seconds"

const minScrapeTimeout = time.Millisecond

type scrapeTimeouts struct {
	enabled bool
	offset  time.Duration
	logger  *slog.Logger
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
		s.logger.Warn("Ignoring invalid scrape timeout header", "header", scrapeTimeoutHeader, "value", value)
		return collectionTimeout
	}
	seconds -= min(s.offset.Seconds(), seconds/2)
	if seconds >= collectionTimeout.Seconds() {
		return collectionTimeout
	}
	return max(time.Duration(seconds*float64(time.Second)), minScrapeTimeout)
}
