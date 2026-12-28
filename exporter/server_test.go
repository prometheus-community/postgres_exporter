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

package exporter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/common/promslog"
)

func TestGetServerRetryHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	started := time.Now()
	_, err := NewServers().GetServer(ctx, "invalid dsn")

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("GetServer() error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Fatalf("GetServer() returned after %v, want cancellation before retry delay completed", elapsed)
	}
}

func TestExporterCloseServersPreventsNewConnections(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	e := NewExporter(nil, slog.Default())
	e.CloseServers()
	e.CloseServers()

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	server, err := e.servers.GetServer(ctx, "postgres://test@"+listener.Addr().String()+"/postgres?sslmode=disable&connect_timeout=1")
	if server != nil || err == nil {
		t.Fatalf("GetServer() after close returned server = %t, error = %v", server != nil, err)
	}
	if err := listener.SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, err := listener.Accept()
	if err == nil {
		conn.Close()
		t.Fatal("GetServer() opened a database connection after CloseServers()")
	}
	if netErr, ok := err.(net.Error); !ok || !netErr.Timeout() {
		t.Fatalf("Accept() error = %v, want timeout", err)
	}
}

func TestCollectKeepsConnectionUsedByAnotherScrape(t *testing.T) {
	const dsn = "postgres://localhost/postgres"
	for _, autoDiscover := range []bool{false, true} {
		t.Run(fmt.Sprintf("autoDiscoverDatabases=%t", autoDiscover), func(t *testing.T) {
			db, _, err := sqlmock.New()
			if err != nil {
				t.Fatalf("creating mock database: %v", err)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			conn, err := db.Conn(context.Background())
			if err != nil {
				t.Fatalf("Conn() error = %v", err)
			}
			defer conn.Close()

			e := NewExporter([]string{dsn}, promslog.NewNopLogger(), AutoDiscoverDatabases(autoDiscover))
			e.servers.servers[dsn] = &Server{db: db, logger: promslog.NewNopLogger()}
			e.CollectWithTimeout(make(chan prometheus.Metric, 10), 10*time.Millisecond)

			if got := testutil.ToFloat64(e.psqlUp); got != 1 {
				t.Errorf("pg_up = %v, want 1", got)
			}
			if got := testutil.ToFloat64(e.error); got != 1 {
				t.Errorf("pg_exporter_last_scrape_error = %v, want 1", got)
			}
			if err := conn.Close(); err != nil {
				t.Fatalf("releasing connection: %v", err)
			}
			if err := db.Ping(); err != nil {
				t.Errorf("connection was closed by the timed out scrape: %v", err)
			}
		})
	}
}
