// Copyright 2022 The Prometheus Authors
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
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus-community/postgres_exporter/internal/metricutil"
	"github.com/prometheus/client_golang/prometheus"
)

// collectorScope describes whether a collector's data is specific to the
// database it is connected to, or shared across the whole PostgreSQL server.
type collectorScope int

const (
	// serverScope collectors read catalog views or functions that report on
	// the whole PostgreSQL server (e.g. pg_stat_activity, pg_stat_bgwriter,
	// pg_stat_statements) regardless of which database the connection happens
	// to be attached to. They must only ever be run once per server: running
	// them again from a second connection to a different database on the same
	// server would re-report the exact same rows and panic the registry with
	// a duplicate-metric error.
	serverScope collectorScope = iota
	// databaseScope collectors read catalog views that are scoped to the
	// currently connected database (e.g. pg_stat_user_tables). They report
	// different data depending on which database the connection is attached
	// to, and must be run once per database to get complete coverage.
	databaseScope
)

type registeredCollector struct {
	scope  collectorScope
	create func(collectorConfig) (Collector, error)
}

var factories = make(map[string]registeredCollector)

// Namespace for all metrics.
const namespace = "pg"

var (
	// scrapeDurationDesc and scrapeSuccessDesc carry no datname label: a
	// PostgresCollector without database discovery only ever runs each
	// collector once, against its single primary connection, so there is
	// nothing for the label to disambiguate. scrapeDurationDescWithDatname
	// and scrapeSuccessDescWithDatname are used instead once discovery is
	// enabled, where the same collector name can legitimately run
	// concurrently against several databases in one scrape.
	scrapeDurationDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "scrape", "collector_duration_seconds"),
		"postgres_exporter: Duration of a collector scrape.",
		[]string{"collector"},
		nil,
	)
	scrapeSuccessDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "scrape", "collector_success"),
		"postgres_exporter: Whether a collector succeeded.",
		[]string{"collector"},
		nil,
	)
	scrapeDurationDescWithDatname = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "scrape", "collector_duration_seconds"),
		"postgres_exporter: Duration of a collector scrape.",
		[]string{"collector", "datname"},
		nil,
	)
	scrapeSuccessDescWithDatname = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "scrape", "collector_success"),
		"postgres_exporter: Whether a collector succeeded.",
		[]string{"collector", "datname"},
		nil,
	)
)

type Collector interface {
	Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error
}

type collectorConfig struct {
	logger                        *slog.Logger
	excludeDatabases              []string
	longRunningTransactionsConfig config.LongRunningTransactionsConfig
	pgStatStatementsConfig        config.PGStatStatementsConfig
	// databaseDiscoveryEnabled is set when WithDatabaseDiscovery is in
	// effect, i.e. this collector may run concurrently against more than
	// one database in the same scrape. Collectors that only need a datname
	// label to disambiguate that case (see pg_statio_user_indexes.go) should
	// gate it on this flag, so upgrading does not silently add a new label
	// to installs that never opted into discovery.
	databaseDiscoveryEnabled bool
}

func registerCollector(name string, scope collectorScope, createFunc func(collectorConfig) (Collector, error)) {
	if _, ok := config.DefaultCollectorConfig()[name]; !ok {
		panic(fmt.Sprintf("collector %q is not declared in config.DefaultCollectorConfig", name))
	}
	factories[name] = registeredCollector{scope: scope, create: createFunc}
}

// PostgresCollector implements the prometheus.Collector interface.
type PostgresCollector struct {
	Collectors map[string]Collector
	logger     *slog.Logger

	instance                *instance
	closed                  *atomic.Bool  // shared by copies of the collector
	scrapeStatus            *scrapeStatus // shared by copies of the collector
	reportScrapeStatus      bool
	setupInstance           func(context.Context, *instance) error
	CollectionTimeout       time.Duration
	collectorStates         map[string]bool
	excludeDatabases        []string
	longRunningTransactions config.LongRunningTransactionsConfig
	pgStatStatements        config.PGStatStatementsConfig
	wrapLargeCounters       bool
	databaseDiscovery       *databaseDiscoveryConfig
}

// databaseDiscoveryConfig holds the include/exclude filters for
// WithDatabaseDiscovery. Its presence on a PostgresCollector (non-nil) is
// what enables discovery; it carries no other state; the databases it names
// are discovered fresh on every scrape.
type databaseDiscoveryConfig struct {
	includeDatabases []string
	excludeDatabases []string
	// maxConcurrency bounds how many discovered databases are scraped
	// concurrently in a single scrape, so a server with many databases
	// cannot make a scrape open more connections than it can spare.
	maxConcurrency int
}

type Option func(*PostgresCollector) error

// NewPostgresCollector creates a new PostgresCollector.
func NewPostgresCollector(logger *slog.Logger, excludeDatabases []string, dsn string, filters []string, options ...Option) (*PostgresCollector, error) {
	p := &PostgresCollector{
		closed:                  &atomic.Bool{},
		scrapeStatus:            &scrapeStatus{},
		reportScrapeStatus:      true,
		logger:                  logger,
		excludeDatabases:        excludeDatabases,
		collectorStates:         config.DefaultCollectorConfig(),
		longRunningTransactions: defaultLongRunningTransactionsConfig(),
		pgStatStatements:        defaultPGStatStatementsConfig(),
		CollectionTimeout:       time.Minute,
		wrapLargeCounters:       true,
	}
	// Apply options to customize the collector
	for _, o := range options {
		err := o(p)
		if err != nil {
			return nil, err
		}
	}

	f := make(map[string]bool)
	for _, filter := range filters {
		enabled, exist := p.collectorStates[filter]
		if !exist {
			return nil, fmt.Errorf("missing collector: %s", filter)
		}
		if !enabled {
			return nil, fmt.Errorf("disabled collector: %s", filter)
		}
		f[filter] = true
	}
	collectors := make(map[string]Collector)
	for key, enabled := range p.collectorStates {
		if !enabled || (len(f) > 0 && !f[key]) {
			continue
		}
		factory, ok := factories[key]
		if !ok {
			return nil, fmt.Errorf("missing collector factory: %s", key)
		}
		collector, err := factory.create(collectorConfig{
			logger:                        logger.With("collector", key),
			excludeDatabases:              excludeDatabases,
			longRunningTransactionsConfig: p.longRunningTransactions,
			pgStatStatementsConfig:        p.pgStatStatements,
			databaseDiscoveryEnabled:      p.databaseDiscovery != nil,
		})
		if err != nil {
			return nil, err
		}
		collectors[key] = collector
	}

	p.Collectors = collectors

	if dsn == "" {
		return nil, errors.New("empty dsn")
	}

	p.instance = &instance{
		dsn:               dsn,
		wrapLargeCounters: p.wrapLargeCounters,
	}

	return p, nil
}

func WithCollectorStates(states map[string]bool) Option {
	return func(e *PostgresCollector) error {
		merged := config.DefaultCollectorConfig()
		for name, enabled := range states {
			if _, ok := factories[name]; !ok {
				return fmt.Errorf("missing collector: %s", name)
			}
			merged[name] = enabled
		}
		e.collectorStates = merged
		return nil
	}
}

// WithDatabaseDiscovery makes the collector discover every other database on
// the same PostgreSQL server as its primary connection, and run the
// database-scoped collectors against each one over its own connection, in
// addition to the primary database. The set of databases is re-evaluated on
// every scrape, so databases created or dropped after startup are picked up
// without a restart.
//
// Server-scoped collectors are unaffected by this option: they still only
// ever run once, against the primary connection, so they are never
// duplicated no matter how many databases are discovered.
//
// maxConcurrency bounds how many discovered databases are scraped
// concurrently; a value <= 0 falls back to
// config.DefaultAutoDiscoverDatabasesMaxConcurrency so callers can never
// accidentally configure unbounded (or zero, which would deadlock)
// concurrency.
func WithDatabaseDiscovery(includeDatabases, excludeDatabases []string, maxConcurrency int) Option {
	return func(p *PostgresCollector) error {
		if maxConcurrency <= 0 {
			maxConcurrency = config.DefaultAutoDiscoverDatabasesMaxConcurrency
		}
		p.databaseDiscovery = &databaseDiscoveryConfig{
			includeDatabases: includeDatabases,
			excludeDatabases: excludeDatabases,
			maxConcurrency:   maxConcurrency,
		}
		return nil
	}
}

func WithPGStatStatementsConfig(cfg config.PGStatStatementsConfig) Option {
	return func(e *PostgresCollector) error {
		e.pgStatStatements = withPGStatStatementsDefaults(cfg)
		return nil
	}
}

func WithLongRunningTransactionsConfig(cfg config.LongRunningTransactionsConfig) Option {
	return func(e *PostgresCollector) error {
		e.longRunningTransactions = cfg
		return nil
	}
}

func WithCollectionTimeout(s string) Option {
	return func(e *PostgresCollector) error {
		duration, err := time.ParseDuration(s)
		if err != nil {
			return err
		}
		if duration < 1*time.Millisecond {
			return errors.New("timeout must be greater than 1ms")
		}
		e.CollectionTimeout = duration
		return nil
	}
}

// WithWrapLargeCounters configures wrapping 64-bit counters at 2^53.
func WithWrapLargeCounters(wrap bool) Option {
	return func(p *PostgresCollector) error {
		p.wrapLargeCounters = wrap
		return nil
	}
}

// Describe implements the prometheus.Collector interface.
func (p PostgresCollector) Describe(ch chan<- *prometheus.Desc) {
	if p.reportScrapeStatus && p.scrapeStatus != nil {
		p.scrapeStatus.describe(ch)
	}
	if p.databaseDiscovery != nil {
		ch <- scrapeDurationDescWithDatname
		ch <- scrapeSuccessDescWithDatname
		return
	}
	ch <- scrapeDurationDesc
	ch <- scrapeSuccessDesc
}

// Collect implements the prometheus.Collector interface.
func (p PostgresCollector) Collect(ch chan<- prometheus.Metric) {
	if p.closed.Load() {
		return
	}
	begin := time.Now()

	// copy the instance so that concurrent scrapes have independent instances
	inst := p.instance.copy()

	// Eventually, connect this to the http scraping context
	ctx, cancel := context.WithTimeout(context.Background(), p.CollectionTimeout)
	defer cancel()

	// Set up the database connection for the collector.
	var err error
	if p.setupInstance != nil {
		err = p.setupInstance(ctx, inst)
	} else {
		err = inst.setup(ctx)
	}
	defer inst.Close()
	if err != nil {
		p.logger.Error("Error opening connection to database", "err", config.RedactError(err, inst.dsn))
		if p.reportScrapeStatus && p.scrapeStatus != nil {
			p.scrapeStatus.collect(ch, time.Since(begin), false, true)
		}
		return
	}
	hasError := p.collectFromConnection(ctx, inst, ch, nil)

	if p.databaseDiscovery != nil && !p.closed.Load() && p.hasDatabaseScopedCollectors() {
		if p.collectDiscoveredDatabases(ctx, inst, ch) {
			hasError = true
		}
	}
	if p.reportScrapeStatus && p.scrapeStatus != nil {
		p.scrapeStatus.collect(ch, time.Since(begin), true, hasError)
	}
}

func (p PostgresCollector) hasDatabaseScopedCollectors() bool {
	for name := range p.Collectors {
		if factories[name].scope == databaseScope {
			return true
		}
	}
	return false
}

// collectDiscoveredDatabases discovers every other database on the same
// PostgreSQL server as primary, then runs the database-scoped Collectors
// against each one over its own connection. The set of databases is
// rediscovered on every call, so databases created or dropped after startup
// are picked up without a restart; no state is kept between calls. At most
// databaseDiscovery.maxConcurrency databases are scraped at once, so a
// server with many databases cannot make a single scrape exhaust its
// connection slots. ctx carries the single deadline for the whole call, so a
// server with more databases than fit in one batch cannot make the overall
// scrape run past CollectionTimeout.
func (p PostgresCollector) collectDiscoveredDatabases(ctx context.Context, primary *instance, ch chan<- prometheus.Metric) bool {
	databases, err := discoverDatabases(ctx, primary.getDB(), p.databaseDiscovery.includeDatabases, p.databaseDiscovery.excludeDatabases)
	if err != nil {
		p.logger.Error("failed to discover databases", "err", config.RedactError(err, primary.dsn))
		return true
	}

	var hasError atomic.Bool
	collectDatabase := func(ctx context.Context, database string) {
		if p.closed.Load() {
			return
		}
		inst, err := primary.withDatabase(database)
		if err != nil {
			p.logger.Error("failed to build connection for discovered database", "database", database, "err", config.RedactError(err, primary.dsn))
			hasError.Store(true)
			return
		}
		defer inst.Close()
		if err := inst.setup(ctx); err != nil {
			p.logger.Error("failed to connect to discovered database", "database", database, "err", config.RedactError(err, inst.dsn))
			hasError.Store(true)
			return
		}
		scope := databaseScope
		if p.collectFromConnection(ctx, inst, ch, &scope) {
			hasError.Store(true)
		}
	}
	forEachDatabase(ctx, databases, p.databaseDiscovery.maxConcurrency, collectDatabase)
	return hasError.Load()
}

// collectFromConnection runs the Collectors matching scope against inst,
// sending their metrics to ch. A nil scope runs every Collector.
// It returns true if any collector returned a non-ErrNoData error.
func (p PostgresCollector) collectFromConnection(ctx context.Context, inst *instance, ch chan<- prometheus.Metric, scope *collectorScope) bool {
	includeDatname := p.databaseDiscovery != nil
	var hasError atomic.Bool
	wg := sync.WaitGroup{}
	for name, c := range p.Collectors {
		if scope != nil && factories[name].scope != *scope {
			continue
		}
		wg.Add(1)
		go func(name string, c Collector) {
			defer wg.Done()
			if err := execute(ctx, name, c, inst, ch, p.logger, includeDatname); err != nil && !IsNoDataError(err) {
				hasError.Store(true)
			}
		}(name, c)
	}
	wg.Wait()
	return hasError.Load()
}

func (p *PostgresCollector) withCollectors(names map[string]bool, reportScrapeStatus bool) *PostgresCollector {
	filtered := *p
	filtered.reportScrapeStatus = reportScrapeStatus
	filtered.Collectors = make(map[string]Collector, len(names))
	for name := range names {
		if c, ok := p.Collectors[name]; ok {
			filtered.Collectors[name] = c
		}
	}
	return &filtered
}

// Close prevents the collector from starting new database work.
func (p *PostgresCollector) Close() error {
	p.closed.Store(true)
	return p.instance.Close()
}

func execute(ctx context.Context, name string, c Collector, instance *instance, ch chan<- prometheus.Metric, logger *slog.Logger, includeDatname bool) error {
	begin := time.Now()
	// Buffer the collector's metrics so that nothing is exposed if Update fails
	// part way through, e.g. after some rows were already processed.
	buf := make(chan prometheus.Metric)
	collected := make(chan []prometheus.Metric)
	go func() {
		var metrics []prometheus.Metric
		for m := range buf {
			metrics = append(metrics, m)
		}
		collected <- metrics
	}()
	err := c.Update(ctx, instance, buf)
	close(buf)
	metrics := <-collected
	if err == nil {
		for _, m := range metrics {
			ch <- m
		}
	}
	duration := time.Since(begin)
	var success float64

	if err != nil {
		if IsNoDataError(err) {
			logger.Debug("collector returned no data", "name", name, "duration_seconds", duration.Seconds(), "err", err)
		} else {
			logger.Error("collector failed", "name", name, "duration_seconds", duration.Seconds(), "err", err)
		}
		success = 0
	} else {
		logger.Debug("collector succeeded", "name", name, "duration_seconds", duration.Seconds())
		success = 1
	}

	durationDesc, successDesc := scrapeDurationDesc, scrapeSuccessDesc
	labels := []string{name}
	if includeDatname {
		durationDesc, successDesc = scrapeDurationDescWithDatname, scrapeSuccessDescWithDatname
		labels = []string{name, instance.database}
	}
	ch <- prometheus.MustNewConstMetric(durationDesc, prometheus.GaugeValue, duration.Seconds(), labels...)
	ch <- prometheus.MustNewConstMetric(successDesc, prometheus.GaugeValue, success, labels...)
	return err
}

// ErrNoData indicates the collector found no data to collect, but had no other error.
var ErrNoData = errors.New("collector returned no data")

func IsNoDataError(err error) bool {
	return err == ErrNoData
}

func Int32(m sql.NullInt32) float64 {
	mM := 0.0
	if m.Valid {
		mM = float64(m.Int32)
	}
	return mM
}

// nullFloat64Value returns the value, or 0 if it is NULL. Use it only where
// NULL really means zero; otherwise skip the metric.
func nullFloat64Value(value sql.NullFloat64) float64 {
	if !value.Valid {
		return 0
	}
	return value.Float64
}

// nullMillisecondsToSeconds converts a millisecond value to seconds, treating
// NULL as 0 like nullFloat64Value.
func nullMillisecondsToSeconds(value sql.NullFloat64) float64 {
	return nullFloat64Value(value) / 1000
}

func int64CounterValue(value sql.NullInt64, wrap bool) float64 {
	if !value.Valid {
		return 0
	}

	return metricutil.Int64CounterValue(value.Int64, wrap)
}
