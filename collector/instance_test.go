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
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/blang/semver/v4"
)

func TestInstanceWithDatabase(t *testing.T) {
	tests := []struct {
		name    string
		dsn     string
		want    string
		wantErr bool
	}{
		{name: "postgresql URI", dsn: "postgresql://user:pass@localhost:5432/postgres?sslmode=disable", want: "postgresql://user:pass@localhost:5432?dbname=other&sslmode=disable"},
		{name: "postgres URI", dsn: "postgres://localhost/postgres", want: "postgres://localhost?dbname=other"},
		{name: "connstring", dsn: "host=localhost port=5432 dbname=postgres", want: "postgresql://localhost:5432?dbname=other"},
		{name: "connstring with options", dsn: "host=localhost port=5432 dbname=postgres options='-c statement_timeout=5000'", want: "postgresql://localhost:5432?dbname=other&options=-c+statement_timeout%3D5000"},
		{name: "unparsable", dsn: "not a dsn", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			primary := &instance{dsn: test.dsn, wrapLargeCounters: true, version: semver.MustParse("15.2.0")}
			got, err := primary.withDatabase("other")
			if test.wantErr {
				if err == nil {
					t.Fatalf("withDatabase() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("withDatabase() error = %v", err)
			}
			if got.dsn != test.want {
				t.Fatalf("withDatabase() dsn = %q, want %q", got.dsn, test.want)
			}
			if got.wrapLargeCounters != primary.wrapLargeCounters {
				t.Fatalf("withDatabase() wrapLargeCounters = %v, want %v", got.wrapLargeCounters, primary.wrapLargeCounters)
			}
			if !got.version.EQ(primary.version) {
				t.Fatalf("withDatabase() version = %v, want %v", got.version, primary.version)
			}
		})
	}
}

func TestInstanceSetupCanceledWhileWaitingForVersion(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	// Keep connect_timeout longer than the test. It only covers startup.
	inst := &instance{dsn: "postgresql://test@" + listener.Addr().String() + "/test?sslmode=disable&connect_timeout=30"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		defer inst.Close()
		done <- inst.setup(ctx)
	}()

	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	// Consume the startup message.
	var size uint32
	if err := binary.Read(conn, binary.BigEndian, &size); err != nil {
		t.Fatal(err)
	}
	if _, err := io.CopyN(io.Discard, conn, int64(size)-4); err != nil {
		t.Fatal(err)
	}

	// AuthenticationOk, BackendKeyData, ReadyForQuery.
	if _, err := conn.Write([]byte{
		'R', 0, 0, 0, 8, 0, 0, 0, 0,
		'K', 0, 0, 0, 12, 0, 0, 0, 1, 0, 0, 0, 2,
		'Z', 0, 0, 0, 5, 'I',
	}); err != nil {
		t.Fatal(err)
	}

	// Wait for the version query, then withhold the response.
	const query = "SELECT version();\x00"
	var msg [5 + len(query)]byte
	if _, err := io.ReadFull(conn, msg[:]); err != nil {
		t.Fatal(err)
	}
	if msg[0] != 'Q' || string(msg[5:]) != query {
		t.Fatalf("expected version query, got %q", msg)
	}
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) && !errors.Is(err, context.Canceled) {
			t.Fatalf("setup() error = %v, want a closed connection or canceled context", err)
		}
	case <-time.After(time.Until(deadline)):
		t.Fatal("setup still waiting for the version response after cancellation")
	}
}
