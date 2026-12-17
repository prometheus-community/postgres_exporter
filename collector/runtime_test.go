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
	"bytes"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus-community/postgres_exporter/config"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/promslog"
)

func TestConfigCollectorDefaultsHaveRegisteredFactories(t *testing.T) {
	for name := range config.DefaultCollectorConfig() {
		if _, ok := factories[name]; !ok {
			t.Errorf("collector %q has a configured default but no registered factory", name)
		}
	}
}

func TestNewRuntimeRequiresValidatedConfig(t *testing.T) {
	runtime, err := NewRuntime(config.ValidatedConfig{}, promslog.NewNopLogger())
	if err == nil {
		t.Fatal("NewRuntime() error = nil, want error")
	}
	if runtime != nil {
		t.Fatalf("NewRuntime() runtime = %v, want nil", runtime)
	}
}

func TestNewRuntimeCollectorsWithoutDataSource(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	if got, want := len(runtime.Collectors()), 1; got != want {
		t.Fatalf("len(Collectors()) = %d, want %d", got, want)
	}
}

func TestNewRuntimeCollectorsWithDataSource(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	if got, want := len(runtime.Collectors()), 2; got != want {
		t.Fatalf("len(Collectors()) = %d, want %d", got, want)
	}
}

func TestNewRuntimePropagatesWrapLargeCounters(t *testing.T) {
	dsn := "postgresql://localhost:5432/postgres?sslmode=disable"
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{dsn}
	cfg.WrapLargeCounters = false
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	pc := runtime.postgresCollector
	if pc.instance.wrapLargeCounters {
		t.Fatal("postgres collector wrapLargeCounters = true, want false")
	}
}

func TestRuntimeFilteredCollectors(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	cfg.Collectors[config.CollectorStatStatements] = true
	cfg.Collectors[config.CollectorLocks] = false
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	var enabled, allButStatStatements []string
	for name := range runtime.postgresCollector.Collectors {
		enabled = append(enabled, name)
		if name != config.CollectorStatStatements {
			allButStatStatements = append(allButStatStatements, name)
		}
	}
	slices.Sort(enabled)
	slices.Sort(allButStatStatements)

	tests := []struct {
		name        string
		include     []string
		exclude     []string
		want        []string
		wantLegacy  bool
		wantUnknown int
		wantErr     string
	}{
		{
			name:       "no filter",
			want:       enabled,
			wantLegacy: true,
		},
		{
			name:    "include selects only listed collectors without the legacy exporter",
			include: []string{config.CollectorStatStatements, config.CollectorDatabase, config.CollectorStatStatements},
			want:    []string{config.CollectorDatabase, config.CollectorStatStatements},
		},
		{
			name:       "exclude removes listed collectors and keeps the legacy exporter",
			exclude:    []string{config.CollectorStatStatements, config.CollectorLocks},
			want:       allButStatStatements,
			wantLegacy: true,
		},
		{
			name:    "include and exclude together",
			include: []string{config.CollectorDatabase},
			exclude: []string{config.CollectorStatStatements},
			wantErr: "include and exclude filters cannot be combined",
		},
		{
			name:    "include unknown collector",
			include: []string{"no_such_collector"},
			wantErr: `unknown collector "no_such_collector"`,
		},
		{
			name:        "exclude ignores an unknown collector",
			exclude:     []string{"no_such_collector"},
			want:        enabled,
			wantLegacy:  true,
			wantUnknown: 1,
		},
		{
			name:        "exclude counts each unknown collector once",
			exclude:     []string{config.CollectorStatStatements, "no_such_collector", "no_such_collector", "other_collector"},
			want:        allButStatStatements,
			wantLegacy:  true,
			wantUnknown: 2,
		},
		{
			name:    "include collector disabled by configuration",
			include: []string{config.CollectorLocks},
			wantErr: `collector "locks" is disabled`,
		},
		{
			name:    "exclude every enabled collector",
			exclude: enabled,
			wantErr: "exclude filter removes every enabled collector",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			collectors, err := runtime.FilteredCollectors(test.include, test.exclude)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("FilteredCollectors() error = %v, want error containing %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("FilteredCollectors() error = %v", err)
			}

			var got []string
			hasLegacy, hasUnknown, gotUnknown := false, false, 0
			for _, c := range collectors {
				switch c := c.(type) {
				case *PostgresCollector:
					for name := range c.Collectors {
						got = append(got, name)
					}
				case unknownExcludedCollectors:
					hasUnknown, gotUnknown = true, int(c)
				default:
					hasLegacy = hasLegacy || c == prometheus.Collector(runtime.exporter)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Fatalf("collectors = %v, want %v", got, test.want)
			}
			if hasLegacy != test.wantLegacy {
				t.Fatalf("legacy exporter present = %t, want %t", hasLegacy, test.wantLegacy)
			}
			if wantMetric := len(test.exclude) > 0; hasUnknown != wantMetric {
				t.Fatalf("unknown excluded collectors metric present = %t, want %t", hasUnknown, wantMetric)
			}
			if gotUnknown != test.wantUnknown {
				t.Fatalf("unknown excluded collectors = %d, want %d", gotUnknown, test.wantUnknown)
			}
			if got := len(runtime.postgresCollector.Collectors); got != len(enabled) {
				t.Fatalf("runtime collectors = %d after filtering, want %d", got, len(enabled))
			}
		})
	}
}

func TestRuntimeFilteredCollectorsWarnsAboutUnknownExcludedCollectors(t *testing.T) {
	validated, err := config.NewConfigWithDefaults().Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	var logs bytes.Buffer
	runtime, err := NewRuntime(validated, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	if _, err := runtime.FilteredCollectors(nil, []string{config.CollectorSettings, "no_such_collector"}); err != nil {
		t.Fatalf("FilteredCollectors() error = %v", err)
	}
	var warning string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "Ignoring unknown collectors in exclude filter") {
			warning = line
		}
	}
	if !strings.Contains(warning, "level=WARN") || !strings.Contains(warning, "no_such_collector") || strings.Contains(warning, config.CollectorSettings) {
		t.Fatalf("warning = %q, want a WARN naming only no_such_collector; logs:\n%s", warning, logs.String())
	}
}

func TestHasDatabaseScopedCollectors(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	cfg.AutoDiscoverDatabases = true
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	tests := []struct {
		name    string
		include []string
		want    bool
	}{
		{name: "server-scoped only", include: []string{config.CollectorSettings, config.CollectorDatabase}, want: false},
		{name: "database-scoped only", include: []string{config.CollectorStatUserTables}, want: true},
		{name: "mixed", include: []string{config.CollectorSettings, config.CollectorStatUserTables}, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			collectors, err := runtime.FilteredCollectors(test.include, nil)
			if err != nil {
				t.Fatalf("FilteredCollectors() error = %v", err)
			}
			pc := collectors[0].(*PostgresCollector)
			if pc.databaseDiscovery == nil {
				t.Fatal("databaseDiscovery is nil, want set")
			}
			if got := pc.hasDatabaseScopedCollectors(); got != test.want {
				t.Fatalf("hasDatabaseScopedCollectors() = %t, want %t", got, test.want)
			}
		})
	}
	if !runtime.postgresCollector.hasDatabaseScopedCollectors() {
		t.Fatal("hasDatabaseScopedCollectors() = false for the unfiltered collector, want true")
	}
}

func TestRuntimeFilteredCollectorsWithoutDataSource(t *testing.T) {
	validated, err := config.NewConfigWithDefaults().Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	collectors, err := runtime.FilteredCollectors([]string{config.CollectorDatabase}, nil)
	if err != nil {
		t.Fatalf("FilteredCollectors() error = %v", err)
	}
	if len(collectors) != 0 {
		t.Fatalf("FilteredCollectors() = %v, want none", collectors)
	}
}

func TestNewRuntimeOnlyEnablesDatabaseDiscoveryWhenAutoDiscoverDatabasesIsSet(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	if runtime.postgresCollector.databaseDiscovery != nil {
		t.Fatal("databaseDiscovery is set, want nil when AutoDiscoverDatabases is false")
	}
}

func TestNewRuntimeEnablesDatabaseDiscoveryWithAutoDiscoverDatabases(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	cfg.AutoDiscoverDatabases = true
	cfg.IncludeDatabases = []string{"included"}
	cfg.ExcludeDatabases = []string{"excluded"}
	cfg.AutoDiscoverDatabasesMaxConcurrency = 7
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	discovery := runtime.postgresCollector.databaseDiscovery
	if discovery == nil {
		t.Fatal("databaseDiscovery is nil, want set when AutoDiscoverDatabases is true")
	}
	if got, want := discovery.includeDatabases, cfg.IncludeDatabases; len(got) != 1 || got[0] != want[0] {
		t.Errorf("includeDatabases = %v, want %v", got, want)
	}
	if got, want := discovery.excludeDatabases, cfg.ExcludeDatabases; len(got) != 1 || got[0] != want[0] {
		t.Errorf("excludeDatabases = %v, want %v", got, want)
	}
	if got, want := discovery.maxConcurrency, cfg.AutoDiscoverDatabasesMaxConcurrency; got != want {
		t.Errorf("maxConcurrency = %d, want %d", got, want)
	}
}

func TestNewRuntimePropagatesLongRunningTransactionsThreshold(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
	cfg.Collectors[config.CollectorLongRunningTransactions] = true
	cfg.LongRunningTransactions.Threshold = 5 * time.Minute
	validated, err := cfg.Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	pc := runtime.postgresCollector
	collector, ok := pc.Collectors[config.CollectorLongRunningTransactions].(*PGLongRunningTransactionsCollector)
	if !ok {
		t.Fatalf("collector type = %T, want *PGLongRunningTransactionsCollector", collector)
	}
	if got, want := collector.threshold, 5*time.Minute; got != want {
		t.Fatalf("threshold = %v, want %v", got, want)
	}
}

func TestRuntimeClosePreventsCollectorConnections(t *testing.T) {
	for index, name := range []string{"legacy", "native", "filtered"} {
		t.Run(name, func(t *testing.T) {
			listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			cfg := config.NewConfigWithDefaults()
			cfg.DataSourceNames = []string{"postgres://test@" + listener.Addr().String() + "/postgres?sslmode=disable&connect_timeout=1"}
			cfg.CollectionTimeout = 250 * time.Millisecond
			validated, err := cfg.Validate()
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewRuntime(validated, promslog.NewNopLogger())
			if err != nil {
				t.Fatal(err)
			}
			registry := prometheus.NewRegistry()
			collectors := runtime.Collectors()
			if name == "filtered" {
				filtered, err := runtime.FilteredCollectors([]string{config.CollectorDatabase}, nil)
				if err != nil {
					t.Fatal(err)
				}
				registry.MustRegister(filtered...)
			} else {
				registry.MustRegister(collectors[index])
			}
			for range 2 {
				if err := runtime.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := registry.Gather(); err != nil {
				t.Fatal(err)
			}
			if err := listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			conn, err := listener.Accept()
			if err == nil {
				conn.Close()
				t.Fatal("collector opened a database connection after Runtime.Close()")
			}
			if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
				t.Fatalf("Accept() error = %v, want timeout", err)
			}
		})
	}
}

func TestRuntimeFilteredCollectorsWithTimeout(t *testing.T) {
	cfg := config.NewConfigWithDefaults()
	cfg.DataSourceNames = []string{"postgresql://localhost:5432/postgres?sslmode=disable"}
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

	if got := runtime.CollectionTimeout(); got != time.Minute {
		t.Fatalf("CollectionTimeout() = %v, want %v", got, time.Minute)
	}

	tests := []struct {
		name          string
		include       []string
		exclude       []string
		timeout       time.Duration
		wantLimited   bool
		wantLegacy    bool
		wantUnchanged bool
	}{
		{name: "zero keeps the runtime collectors", timeout: 0, wantLegacy: true, wantUnchanged: true},
		{name: "equal keeps the runtime collectors", timeout: time.Minute, wantLegacy: true, wantUnchanged: true},
		{name: "longer keeps the runtime collectors", timeout: 2 * time.Minute, wantLegacy: true, wantUnchanged: true},
		{name: "shorter unfiltered", timeout: 5 * time.Second, wantLimited: true, wantLegacy: true},
		{name: "shorter with include", include: []string{config.CollectorSettings}, timeout: 5 * time.Second, wantLimited: true},
		{name: "shorter with exclude", exclude: []string{config.CollectorSettings, "no_such_collector"}, timeout: 5 * time.Second, wantLimited: true, wantLegacy: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			collectors, err := runtime.FilteredCollectorsWithTimeout(test.include, test.exclude, test.timeout)
			if err != nil {
				t.Fatalf("FilteredCollectorsWithTimeout() error = %v", err)
			}

			var native *PostgresCollector
			hasLegacy, hasUnknown := false, false
			for _, c := range collectors {
				switch c := c.(type) {
				case *PostgresCollector:
					native = c
				case timeoutExporter:
					hasLegacy = true
					if !test.wantLimited {
						t.Fatal("legacy exporter wrapped with a timeout, want the runtime exporter")
					}
					if c.Exporter != runtime.exporter || c.timeout != test.timeout {
						t.Fatalf("legacy exporter = %p with timeout %v, want %p with %v", c.Exporter, c.timeout, runtime.exporter, test.timeout)
					}
				case unknownExcludedCollectors:
					hasUnknown = true
				default:
					if c != prometheus.Collector(runtime.exporter) {
						t.Fatalf("unexpected collector %T", c)
					}
					hasLegacy = true
					if test.wantLimited {
						t.Fatal("legacy exporter not wrapped with a timeout")
					}
				}
			}

			if hasLegacy != test.wantLegacy {
				t.Fatalf("legacy exporter present = %t, want %t", hasLegacy, test.wantLegacy)
			}
			if hasUnknown != (len(test.exclude) > 0) {
				t.Fatalf("unknown excluded collectors metric present = %t, want %t", hasUnknown, len(test.exclude) > 0)
			}
			if native == nil {
				t.Fatal("native collector missing")
			}
			if test.wantUnchanged && native != runtime.postgresCollector {
				t.Fatal("native collector is a copy, want the runtime collector")
			}
			wantTimeout := time.Minute
			if test.wantLimited {
				wantTimeout = test.timeout
				if native == runtime.postgresCollector {
					t.Fatal("native collector is the runtime collector, want a copy")
				}
			}
			if native.CollectionTimeout != wantTimeout {
				t.Fatalf("native CollectionTimeout = %v, want %v", native.CollectionTimeout, wantTimeout)
			}
			if runtime.postgresCollector.CollectionTimeout != time.Minute {
				t.Fatalf("runtime CollectionTimeout = %v after filtering, want %v", runtime.postgresCollector.CollectionTimeout, time.Minute)
			}
		})
	}
}

func TestRuntimeFilteredCollectorsWithTimeoutRejectsInvalidFilter(t *testing.T) {
	validated, err := config.NewConfigWithDefaults().Validate()
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	runtime, err := NewRuntime(validated, promslog.NewNopLogger())
	if err != nil {
		t.Fatalf("NewRuntime() error = %v", err)
	}
	defer runtime.Close()

	if _, err := runtime.FilteredCollectorsWithTimeout([]string{"no_such_collector"}, nil, time.Second); err == nil {
		t.Fatal("FilteredCollectorsWithTimeout() error = nil, want error")
	}
}
