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
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus-community/postgres_exporter/exporter"
	"github.com/prometheus/client_golang/prometheus"
)

type Runtime struct {
	exporter          *exporter.Exporter
	postgresCollector *PostgresCollector
	collectorStates   map[string]bool
	collectionTimeout time.Duration
	logger            *slog.Logger
}

type timeoutExporter struct {
	*exporter.Exporter
	timeout time.Duration
}

func (e timeoutExporter) Collect(ch chan<- prometheus.Metric) {
	e.CollectWithTimeout(ch, e.timeout)
}

// scrapeExcludeUnknownDesc reports how many names in the exclude filter of a
// scrape matched no collector. It is only exposed on scrapes that use the
// filter.
var scrapeExcludeUnknownDesc = prometheus.NewDesc(
	prometheus.BuildFQName(namespace, "scrape", "exclude_unknown_collectors"),
	"postgres_exporter: Number of collector names in the exclude filter of this scrape that matched no collector.",
	nil,
	nil,
)

// unknownExcludedCollectors exposes scrapeExcludeUnknownDesc for one scrape.
type unknownExcludedCollectors int

func (u unknownExcludedCollectors) Describe(ch chan<- *prometheus.Desc) {
	ch <- scrapeExcludeUnknownDesc
}

func (u unknownExcludedCollectors) Collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(scrapeExcludeUnknownDesc, prometheus.GaugeValue, float64(u))
}

func NewRuntime(validatedConfig config.ValidatedConfig, logger *slog.Logger) (*Runtime, error) {
	if !validatedConfig.Valid() {
		return nil, errors.New("config has not been validated; obtain a ValidatedConfig from Config.Validate")
	}
	if logger == nil {
		logger = slog.Default()
	}
	cfg := validatedConfig.Config()

	exporterCollector := exporter.NewExporter(cfg.DataSourceNames, logger, exporterOptions(cfg)...)
	collectorStates := config.DefaultCollectorConfig()
	maps.Copy(collectorStates, cfg.Collectors)
	runtime := &Runtime{
		exporter:          exporterCollector,
		collectorStates:   collectorStates,
		collectionTimeout: cfg.CollectionTimeout,
		logger:            logger,
	}

	if len(cfg.DataSourceNames) == 0 {
		return runtime, nil
	}

	opts := []Option{
		WithCollectionTimeout(cfg.CollectionTimeout.String()),
		WithCollectorStates(cfg.Collectors),
		WithLongRunningTransactionsConfig(cfg.LongRunningTransactions),
		WithPGStatStatementsConfig(cfg.PGStatStatements),
		WithWrapLargeCounters(cfg.WrapLargeCounters),
	}
	if cfg.AutoDiscoverDatabases {
		// Run the database-scoped collectors (stat_user_tables,
		// statio_user_tables, statio_user_indexes, ...) against every other
		// database on the server too. Server-scoped collectors are
		// unaffected: they still only ever run once, against
		// DataSourceNames[0], so they are never duplicated.
		opts = append(opts, WithDatabaseDiscovery(cfg.IncludeDatabases, cfg.ExcludeDatabases, cfg.AutoDiscoverDatabasesMaxConcurrency))
	}

	postgresCollector, err := NewPostgresCollector(
		logger,
		cfg.ExcludeDatabases,
		cfg.DataSourceNames[0],
		nil,
		opts...,
	)
	if err != nil {
		runtime.Close()
		return nil, fmt.Errorf("create postgres collector: %w", err)
	}
	runtime.postgresCollector = postgresCollector

	return runtime, nil
}

func (r *Runtime) Collectors() []prometheus.Collector {
	collectors := []prometheus.Collector{r.exporter}
	if r.postgresCollector != nil {
		collectors = append(collectors, r.postgresCollector)
	}
	return collectors
}

// FilteredCollectors returns the collectors for a scrape that is restricted
// to a subset of the enabled collectors, named as in the --collector.<name>
// flags. With neither filter set it returns Collectors(). The two filters
// cannot be combined.
//
// include runs only the named collectors, without the legacy exporter. Every
// name must be known and enabled.
//
// exclude runs every enabled collector except the named ones, together with
// the legacy exporter. Unknown names are logged and ignored, so that a
// collector that is renamed or removed cannot fail the whole scrape, and their
// number is reported in pg_scrape_exclude_unknown_collectors. Excluding every
// enabled collector is an error.
func (r *Runtime) FilteredCollectors(include, exclude []string) ([]prometheus.Collector, error) {
	if len(include) > 0 && len(exclude) > 0 {
		return nil, errors.New("include and exclude filters cannot be combined")
	}
	if len(include) == 0 && len(exclude) == 0 {
		return r.Collectors(), nil
	}

	selected := make(map[string]bool)
	var collectors []prometheus.Collector
	if len(include) > 0 {
		for _, name := range include {
			enabled, known := r.collectorStates[name]
			if !known {
				return nil, fmt.Errorf("unknown collector %q", name)
			}
			if !enabled {
				return nil, fmt.Errorf("collector %q is disabled", name)
			}
			selected[name] = true
		}
	} else {
		var unknown []string
		for _, name := range exclude {
			if _, known := r.collectorStates[name]; !known && !slices.Contains(unknown, name) {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			r.logger.Warn("Ignoring unknown collectors in exclude filter", "collectors", unknown)
		}
		for name, enabled := range r.collectorStates {
			if enabled && !slices.Contains(exclude, name) {
				selected[name] = true
			}
		}
		if len(selected) == 0 {
			return nil, errors.New("exclude filter removes every enabled collector")
		}
		collectors = append(collectors, r.exporter, unknownExcludedCollectors(len(unknown)))
	}
	if r.postgresCollector != nil {
		collectors = append(collectors, r.postgresCollector.withCollectors(selected))
	}
	return collectors, nil
}

func (r *Runtime) CollectionTimeout() time.Duration {
	return r.collectionTimeout
}

func (r *Runtime) FilteredCollectorsWithTimeout(include, exclude []string, timeout time.Duration) ([]prometheus.Collector, error) {
	collectors, err := r.FilteredCollectors(include, exclude)
	if err != nil || timeout <= 0 || timeout >= r.collectionTimeout {
		return collectors, err
	}
	for i, c := range collectors {
		switch c := c.(type) {
		case *exporter.Exporter:
			collectors[i] = timeoutExporter{Exporter: c, timeout: timeout}
		case *PostgresCollector:
			limited := *c
			limited.CollectionTimeout = timeout
			collectors[i] = &limited
		}
	}
	return collectors, nil
}

// Close closes the runtime's collectors, including previously returned collectors.
func (r *Runtime) Close() error {
	var err error
	if r.exporter != nil {
		r.exporter.CloseServers()
	}
	if r.postgresCollector != nil {
		err = errors.Join(err, r.postgresCollector.Close())
	}
	return err
}

func exporterOptions(cfg config.Config) []exporter.ExporterOpt {
	return []exporter.ExporterOpt{
		exporter.DisableDefaultMetrics(cfg.DisableDefaultMetrics),
		exporter.AutoDiscoverDatabases(cfg.AutoDiscoverDatabases),
		exporter.WithCollectionTimeout(cfg.CollectionTimeout),
		exporter.WithUserQueriesPath(cfg.UserQueriesPath),
		exporter.WithConstantLabels(cfg.ConstantLabels),
		exporter.ExcludeDatabases(cfg.ExcludeDatabases),
		exporter.IncludeDatabases(strings.Join(cfg.IncludeDatabases, ",")),
		exporter.WithMetricPrefix(cfg.MetricPrefix),
		exporter.WrapLargeCounters(cfg.WrapLargeCounters),
	}
}
