// Copyright 2023 The Prometheus Authors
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
	"net"
	"regexp"
	"time"

	"github.com/blang/semver/v4"
	"github.com/lib/pq"
	"github.com/prometheus-community/postgres_exporter/config"
)

type instance struct {
	dsn     string
	db      *sql.DB
	version semver.Version
	// versionString is the raw SELECT version() output, for the pg_static metric.
	versionString     string
	database          string
	wrapLargeCounters bool
	// isAurora reports whether the server is Amazon Aurora PostgreSQL.
	// Aurora-specific collectors return ErrNoData when it is false.
	isAurora bool
}

// copy returns a copy of the instance.
func (i *instance) copy() *instance {
	return &instance{
		dsn:               i.dsn,
		wrapLargeCounters: i.wrapLargeCounters,
	}
}

// withDatabase returns a new, unconnected instance whose dsn points at
// database instead of whichever database i's dsn originally targeted. It is
// used to scrape a database discovered alongside i's own primary connection,
// on the same PostgreSQL server.
func (i *instance) withDatabase(database string) (*instance, error) {
	dsn, err := config.NewDSN(i.dsn)
	if err != nil {
		return nil, fmt.Errorf("malformed dsn: %w", err)
	}
	other := &instance{
		dsn:               dsn.WithDatabase(database).GetConnectionString(),
		wrapLargeCounters: i.wrapLargeCounters,
		// database is on the same PostgreSQL server as i, so it runs the same
		// version; skip re-querying it over the new connection.
		version: i.version,
	}
	return other, nil
}

// collectionDialer closes connections that outlive a single scrape.
// With connect_timeout, lib/pq cancels the dial context as soon as the
// socket is connected, so it cannot be used to track the scrape.
type collectionDialer struct {
	collection context.Context
}

func (d *collectionDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

func (d *collectionDialer) DialTimeout(network, address string, timeout time.Duration) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return d.DialContext(ctx, network, address)
}

func (d *collectionDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}

	context.AfterFunc(d.collection, func() {
		// Send a reset on close so lost packets cannot delay TCP teardown.
		// A successful scrape has already closed the connection.
		if tcp, ok := conn.(*net.TCPConn); ok {
			if errors.Is(tcp.SetLinger(0), net.ErrClosed) {
				return
			}
		}

		// Give lib/pq time to send a CancelRequest on a separate connection.
		// Close the original socket if the read is still blocked.
		time.AfterFunc(time.Second, func() { _ = conn.Close() })
	})
	return conn, nil
}

func (i *instance) setup(ctx context.Context) error {
	connector, err := pq.NewConnector(i.dsn)
	if err != nil {
		return err
	}
	connector.Dialer(&collectionDialer{collection: ctx})
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	i.db = db

	if i.version.EQ(semver.Version{}) {
		version, versionString, err := queryVersion(ctx, i.db)
		if err != nil {
			return fmt.Errorf("error querying postgresql version: %w", err)
		}
		i.version, i.versionString = version, versionString
	}

	// aurora_version() only exists on Amazon Aurora PostgreSQL. to_regproc
	// returns NULL instead of raising an error when it is missing, so the
	// check doesn't log errors on regular PostgreSQL servers.
	if err := i.db.QueryRowContext(ctx, "SELECT current_database(), to_regproc('aurora_version') IS NOT NULL").Scan(&i.database, &i.isAurora); err != nil {
		return fmt.Errorf("error querying current database: %w", err)
	}
	return nil
}

func (i *instance) getDB() *sql.DB {
	return i.db
}

func (i *instance) Close() error {
	if i.db == nil {
		return nil
	}
	err := i.db.Close()
	i.db = nil
	return err
}

// Regex used to get the "short-version" from the postgres version field.
// The result of SELECT version() is something like "PostgreSQL 9.6.2 on x86_64-pc-linux-gnu, compiled by gcc (GCC) 6.2.1 20160830, 64-bit"
var versionRegex = regexp.MustCompile(`^\w+ ((\d+)(\.\d+)?(\.\d+)?)`)
var serverVersionRegex = regexp.MustCompile(`^((\d+)(\.\d+)?(\.\d+)?)`)

func queryVersion(ctx context.Context, db *sql.DB) (semver.Version, string, error) {
	var version string
	err := db.QueryRowContext(ctx, "SELECT version();").Scan(&version)
	if err != nil {
		return semver.Version{}, "", err
	}
	submatches := versionRegex.FindStringSubmatch(version)
	if len(submatches) > 1 {
		v, err := semver.ParseTolerant(submatches[1])
		return v, version, err
	}

	// We could also try to parse the version from the server_version field.
	// This is of the format 13.3 (Debian 13.3-1.pgdg100+1)
	err = db.QueryRowContext(ctx, "SHOW server_version;").Scan(&version)
	if err != nil {
		return semver.Version{}, "", err
	}
	submatches = serverVersionRegex.FindStringSubmatch(version)
	if len(submatches) > 1 {
		v, err := semver.ParseTolerant(submatches[1])
		return v, version, err
	}
	return semver.Version{}, "", fmt.Errorf("could not parse version from %q", version)
}
