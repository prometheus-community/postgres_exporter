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

//go:build integration

package collector

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/prometheus/client_golang/prometheus"
)

// openLocksTestDB opens the test database. The pool is closed in a cleanup
// and not with defer, because cleanups run after the test function returns
// and the ones registered later still need the pool.
func openLocksTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := sql.Open("postgres", os.Getenv("DATA_SOURCE_NAME"))
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func collectLocksCount(t *testing.T, db *sql.DB, datname, mode string) float64 {
	t.Helper()

	ch := make(chan prometheus.Metric, 1024)
	c := PGLocksCollector{}
	if err := c.Update(context.Background(), &instance{db: db}, ch); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	close(ch)

	for m := range ch {
		r := readMetric(m)
		if r.labels["datname"] == datname && r.labels["mode"] == mode {
			return r.value
		}
	}
	t.Fatalf("no pg_locks_count series for datname=%q mode=%q", datname, mode)
	return 0
}

// waitForLocksCount polls until the series reaches want, since the blocked
// session needs a moment before its request shows up in pg_locks.
func waitForLocksCount(t *testing.T, db *sql.DB, datname, mode string, want float64) {
	t.Helper()

	var got float64
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if got = collectLocksCount(t, db, datname, mode); got == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pg_locks_count{datname=%q,mode=%q} = %v, want %v", datname, mode, got, want)
}

// blockOnSecondSession runs holder in one transaction and then runs waiter in a
// second transaction, which blocks on the first. It returns once the second
// session is waiting and a cleanup function that releases both.
func blockOnSecondSession(t *testing.T, db *sql.DB, holder, waiter string) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())

	first, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn() error = %v", err)
	}
	second, err := db.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn() error = %v", err)
	}

	if _, err := first.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatalf("BEGIN error = %v", err)
	}
	if _, err := first.ExecContext(ctx, holder); err != nil {
		t.Fatalf("%s error = %v", holder, err)
	}
	if _, err := second.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatalf("BEGIN error = %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Blocks until the first transaction ends or ctx is cancelled.
		_, _ = second.ExecContext(ctx, waiter)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
		// End both transactions before the connections go back to the pool.
		// Otherwise the first one keeps holding its locks, and a later
		// cleanup such as DROP TABLE waits on them.
		_, _ = first.ExecContext(context.Background(), "ROLLBACK")
		_ = first.Close()
		_, _ = second.ExecContext(context.Background(), "ROLLBACK")
		_ = second.Close()
	})
}

func TestPGLocksCollectorCountsRowLockWait(t *testing.T) {
	db := openLocksTestDB(t)

	var datname string
	if err := db.QueryRow("SELECT current_database()").Scan(&datname); err != nil {
		t.Fatalf("current_database() error = %v", err)
	}

	table := fmt.Sprintf("pg_locks_wait_%d", time.Now().UnixNano())
	if _, err := db.Exec("CREATE TABLE " + table + " (id int PRIMARY KEY, v int)"); err != nil {
		t.Fatalf("CREATE TABLE error = %v", err)
	}
	t.Cleanup(func() { _, _ = db.Exec("DROP TABLE " + table) })
	if _, err := db.Exec("INSERT INTO " + table + " VALUES (1, 0)"); err != nil {
		t.Fatalf("INSERT error = %v", err)
	}

	before := collectLocksCount(t, db, datname, "sharelock")

	update := "UPDATE " + table + " SET v = 1 WHERE id = 1"
	blockOnSecondSession(t, db, update, update)

	// The waiter queues a ShareLock on the transaction ID of the holder, a
	// lock whose pg_locks.database is NULL.
	waitForLocksCount(t, db, datname, "sharelock", before+1)
}

func TestPGLocksCollectorCountsSharedObjectLockWait(t *testing.T) {
	db := openLocksTestDB(t)

	var datname string
	if err := db.QueryRow("SELECT current_database()").Scan(&datname); err != nil {
		t.Fatalf("current_database() error = %v", err)
	}

	// COMMENT ON DATABASE locks the shared pg_database entry, which is
	// reported with pg_locks.database = 0.
	before := collectLocksCount(t, db, datname, "shareupdateexclusivelock")
	comment := fmt.Sprintf("COMMENT ON DATABASE %s IS 'pg_locks test'", datname)
	blockOnSecondSession(t, db, comment, comment)

	waitForLocksCount(t, db, datname, "shareupdateexclusivelock", before+1)
}
