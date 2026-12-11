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
	"database/sql"
	"strings"

	"github.com/blang/semver/v4"
	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(statDatabaseConflictsSubsystem, serverScope, NewPGStatDatabaseConflictsCollector)
}

type PGStatDatabaseConflictsCollector struct{}

func NewPGStatDatabaseConflictsCollector(collectorConfig) (Collector, error) {
	return &PGStatDatabaseConflictsCollector{}, nil
}

func statDatabaseConflictsDesc(name, help string) *prometheus.Desc {
	return prometheus.NewDesc(
		prometheus.BuildFQName(namespace, statDatabaseConflictsSubsystem, name),
		help,
		[]string{"datid", "datname"},
		prometheus.Labels{},
	)
}

var (
	statDatabaseConflictsTablespaceDesc = statDatabaseConflictsDesc("tablespace_total", "Number of queries in this database that have been canceled due to dropped tablespaces")
	statDatabaseConflictsLockDesc       = statDatabaseConflictsDesc("lock_total", "Number of queries in this database that have been canceled due to lock timeouts")
	statDatabaseConflictsSnapshotDesc   = statDatabaseConflictsDesc("snapshot_total", "Number of queries in this database that have been canceled due to old snapshots")
	statDatabaseConflictsBufferpinDesc  = statDatabaseConflictsDesc("bufferpin_total", "Number of queries in this database that have been canceled due to pinned buffers")
	statDatabaseConflictsDeadlockDesc   = statDatabaseConflictsDesc("deadlock_total", "Number of queries in this database that have been canceled due to deadlocks")
	// confl_active_logicalslot exists since PostgreSQL 16.
	statDatabaseConflictsActiveLogicalslotDesc = statDatabaseConflictsDesc("active_logicalslot_total", "Number of uses of logical slots in this database that have been canceled due to old snapshots or too low a wal_level on the primary")

	statDatabaseConflictsColumns = []struct {
		name string
		desc *prometheus.Desc
	}{
		{"confl_tablespace", statDatabaseConflictsTablespaceDesc},
		{"confl_lock", statDatabaseConflictsLockDesc},
		{"confl_snapshot", statDatabaseConflictsSnapshotDesc},
		{"confl_bufferpin", statDatabaseConflictsBufferpinDesc},
		{"confl_deadlock", statDatabaseConflictsDeadlockDesc},
		{"confl_active_logicalslot", statDatabaseConflictsActiveLogicalslotDesc},
	}
)

// statDatabaseConflictsColumnCount returns how many of statDatabaseConflictsColumns
// the server's pg_stat_database_conflicts has.
func statDatabaseConflictsColumnCount(version semver.Version) int {
	if version.GTE(semver.MustParse("16.0.0")) {
		return len(statDatabaseConflictsColumns)
	}
	return len(statDatabaseConflictsColumns) - 1
}

func statDatabaseConflictsQuery(columnCount int) string {
	names := []string{"datid", "datname"}
	for _, c := range statDatabaseConflictsColumns[:columnCount] {
		names = append(names, c.name)
	}
	return "SELECT " + strings.Join(names, ", ") + " FROM pg_stat_database_conflicts"
}

func (PGStatDatabaseConflictsCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	columns := statDatabaseConflictsColumns[:statDatabaseConflictsColumnCount(instance.version)]
	rows, err := instance.getDB().QueryContext(ctx, statDatabaseConflictsQuery(len(columns)))
	if err != nil {
		return err
	}
	defer rows.Close()

	type row struct {
		datid, datname string
		values         []sql.NullInt64
	}
	var all []row
	for rows.Next() {
		var datid, datname sql.NullString
		r := row{values: make([]sql.NullInt64, len(columns))}
		dest := []any{&datid, &datname}
		for i := range r.values {
			dest = append(dest, &r.values[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		if !datid.Valid || !datname.Valid {
			continue
		}
		r.datid, r.datname = datid.String, datname.String
		all = append(all, r)
	}
	// Emit nothing if iteration failed part-way, so no partial metric set escapes.
	if err := rows.Err(); err != nil {
		return err
	}

	for _, r := range all {
		for i, c := range columns {
			if !r.values[i].Valid {
				continue
			}
			ch <- prometheus.MustNewConstMetric(c.desc, prometheus.CounterValue,
				int64CounterValue(r.values[i], instance.wrapLargeCounters), r.datid, r.datname)
		}
	}
	return nil
}
