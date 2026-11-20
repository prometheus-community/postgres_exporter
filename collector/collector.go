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
	// scrapeConnectionSuccessDesc is owned by PostgresCollector and emitted on
	// every scrape for its DSN and for every discovered database. Both labels
	// are derived from the DSN rather than from the connection, so a database
	// keeps the same series whether or not the connection could be opened.
	scrapeConnectionSuccessDesc = prometheus.NewDesc(
		prometheus.BuildFQName(namespace, "scrape", "connection_success"),
		"postgres_exporter: Whether a new connection to the target could be opened during this scrape.",
		[]string{"server", "datname"},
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
	ch <- scrapeConnectionSuccessDesc
	if p.databaseDiscovery != nil {
		ch <- scrapeDurationDescWithDatname
		ch <- scrapeSuccessDescWithDatname
		return
	}
	ch <- scrapeDurationDesc
	ch <- scrapeSuccessDesc
}

// Collect implements the prometheus.Collector interface.
//
// Every scrape reports pg_scrape_connection_success for the collector's DSN
// and for each discovered database: 1 if a new connection could be opened and
// answered the initial queries, 0 if not. The metric is separate from
// pg_scrape_collector_success, which only says whether one collector's query
// worked.
func (p PostgresCollector) Collect(ch chan<- prometheus.Metric) {
	// copy the instance so that concurrent scrapes have independent instances
	inst := p.instance.copy()

	// Eventually, connect this to the http scraping context
	ctx, cancel := context.WithTimeout(context.Background(), p.CollectionTimeout)
	defer cancel()

	// The labels come from the DSN rather than from the connection, so the
	// series is the same whether or not the connection can be opened. A DSN
	// that cannot be parsed reports empty labels.
	var server, datname string
	if dsn, err := config.NewDSN(inst.dsn); err == nil {
		server, datname = dsn.Server(), dsn.Database()
	}

	// Set up the database connection for the collector.
	err := inst.setup(ctx)
	defer inst.Close()
	sendConnectionSuccess(ch, server, datname, err == nil)
	if err != nil {
		p.logger.Error("Error opening connection to database", "err", config.RedactError(err, inst.dsn))
		return
	}
	p.collectFromConnection(ctx, inst, ch, nil)

	if p.databaseDiscovery != nil && p.hasDatabaseScopedCollectors() {
		p.collectDiscoveredDatabases(ctx, inst, server, ch)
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

// sendConnectionSuccess reports whether a new connection to the database
// named by server and datname could be opened.
func sendConnectionSuccess(ch chan<- prometheus.Metric, server, datname string, success bool) {
	value := 0.0
	if success {
		value = 1
	}
	ch <- prometheus.MustNewConstMetric(scrapeConnectionSuccessDesc, prometheus.GaugeValue, value, server, datname)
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
// scrape run past CollectionTimeout. Each discovered database reports
// pg_scrape_connection_success under server and its own name, including one
// that the deadline kept the scrape from reaching.
func (p PostgresCollector) collectDiscoveredDatabases(ctx context.Context, primary *instance, server string, ch chan<- prometheus.Metric) {
	databases, err := discoverDatabases(ctx, primary.getDB(), p.databaseDiscovery.includeDatabases, p.databaseDiscovery.excludeDatabases)
	if err != nil {
		p.logger.Error("failed to discover databases", "err", config.RedactError(err, primary.dsn))
		return
	}

	var mu sync.Mutex
	reached := make(map[string]bool, len(databases))
	collectDatabase := func(ctx context.Context, database string) {
		mu.Lock()
		reached[database] = true
		mu.Unlock()
		inst, err := primary.withDatabase(database)
		if err != nil {
			sendConnectionSuccess(ch, server, database, false)
			p.logger.Error("failed to build connection for discovered database", "database", database, "err", config.RedactError(err, primary.dsn))
			return
		}
		defer inst.Close()
		err = inst.setup(ctx)
		sendConnectionSuccess(ch, server, database, err == nil)
		if err != nil {
			p.logger.Error("failed to connect to discovered database", "database", database, "err", config.RedactError(err, inst.dsn))
			return
		}
		scope := databaseScope
		p.collectFromConnection(ctx, inst, ch, &scope)
	}
	forEachDatabase(ctx, databases, p.databaseDiscovery.maxConcurrency, collectDatabase)

	// A database the deadline kept the scrape from reaching still reports, as
	// 0. forEachDatabase has returned, so no collectDatabase call is running.
	for _, database := range databases {
		if !reached[database] {
			p.logger.Error("discovered database was not reached before the collection timeout", "database", database)
			sendConnectionSuccess(ch, server, database, false)
		}
	}
}

// collectFromConnection runs the Collectors matching scope against inst,
// sending their metrics to ch. A nil scope runs every Collector.
func (p PostgresCollector) collectFromConnection(ctx context.Context, inst *instance, ch chan<- prometheus.Metric, scope *collectorScope) {
	includeDatname := p.databaseDiscovery != nil
	wg := sync.WaitGroup{}
	for name, c := range p.Collectors {
		if scope != nil && factories[name].scope != *scope {
			continue
		}
		wg.Add(1)
		go func(name string, c Collector) {
			defer wg.Done()
			execute(ctx, name, c, inst, ch, p.logger, includeDatname)
		}(name, c)
	}
	wg.Wait()
}

func (p *PostgresCollector) withCollectors(names map[string]bool) *PostgresCollector {
	filtered := *p
	filtered.Collectors = make(map[string]Collector, len(names))
	for name := range names {
		if c, ok := p.Collectors[name]; ok {
			filtered.Collectors[name] = c
		}
	}
	return &filtered
}

func (p *PostgresCollector) Close() error {
	return p.instance.Close()
}

func execute(ctx context.Context, name string, c Collector, instance *instance, ch chan<- prometheus.Metric, logger *slog.Logger, includeDatname bool) {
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

func int64CounterValue(value sql.NullInt64, wrap bool) float64 {
	if !value.Valid {
		return 0
	}

	return metricutil.Int64CounterValue(value.Int64, wrap)
}
