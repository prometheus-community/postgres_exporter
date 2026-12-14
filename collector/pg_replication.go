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

	"github.com/prometheus/client_golang/prometheus"
)

func init() {
	registerCollector(replicationSubsystem, serverScope, NewPGReplicationCollector)
}

type PGReplicationCollector struct {
}

func NewPGReplicationCollector(collectorConfig) (Collector, error) {
	return &PGReplicationCollector{}, nil
}

var (
	pgReplicationLag = prometheus.V2.NewDesc(
		prometheus.BuildFQName(
			namespace,
			replicationSubsystem,
			"lag_seconds",
		),
		"Replication lag behind master in seconds",
		prometheus.UnconstrainedLabels([]string{}), nil,
		prometheus.WithUnit("s"),
	)
	pgReplicationIsReplica = prometheus.V2.NewDesc(
		prometheus.BuildFQName(
			namespace,
			replicationSubsystem,
			"is_replica",
		),
		"Indicates if the server is a replica",
		prometheus.UnconstrainedLabels([]string{}), nil,
		prometheus.WithUnit("1"),
	)
	pgReplicationLastReplay = prometheus.V2.NewDesc(
		prometheus.BuildFQName(
			namespace,
			replicationSubsystem,
			"last_replay_seconds",
		),
		"Age of last replay in seconds",
		prometheus.UnconstrainedLabels([]string{}), nil,
		prometheus.WithUnit("s"),
	)

	// The lag is 0 when everything received has been replayed. The receive
	// LSN can be behind the replay LSN: after the WAL receiver (re)starts it
	// reports the start of the segment it streams from until new WAL arrives,
	// so an idle replica would otherwise report the age of the last replayed
	// transaction as lag. That only means "caught up" while a WAL receiver is
	// streaming; a replica replaying from the archive (no WAL receiver) also
	// has receive behind replay while it is behind the primary, so it keeps
	// reporting the replay age. pg_stat_wal_receiver.status is only visible to
	// superusers and pg_read_all_stats (pg_monitor) members; other users get
	// the replay age in that case, as before.
	pgReplicationQuery = `SELECT
	CASE
		WHEN NOT pg_is_in_recovery() THEN 0
		WHEN pg_last_wal_receive_lsn () = pg_last_wal_replay_lsn () THEN 0
		WHEN pg_last_wal_receive_lsn () < pg_last_wal_replay_lsn ()
			AND EXISTS (SELECT 1 FROM pg_stat_wal_receiver WHERE status = 'streaming') THEN 0
		ELSE GREATEST (0, EXTRACT(EPOCH FROM (now() - pg_last_xact_replay_timestamp())))
	END AS lag,
	CASE
		WHEN pg_is_in_recovery() THEN 1
		ELSE 0
	END as is_replica,
	GREATEST (0, EXTRACT(EPOCH FROM (now() - pg_last_xact_replay_timestamp()))) as last_replay`

	// pgReplicationAuroraQuery is used on Amazon Aurora PostgreSQL, which
	// rejects pg_last_xact_replay_timestamp() and, on readers,
	// pg_last_wal_receive_lsn() as not supported.
	pgReplicationAuroraQuery = `SELECT pg_is_in_recovery()::int AS is_replica`
)

func (c *PGReplicationCollector) Update(ctx context.Context, instance *instance, ch chan<- prometheus.Metric) error {
	db := instance.getDB()

	// Aurora reports only is_replica: the replica lag there comes from the
	// aurora_replica_status collector.
	if instance.isAurora {
		var isReplica int64
		if err := db.QueryRowContext(ctx, pgReplicationAuroraQuery).Scan(&isReplica); err != nil {
			return err
		}
		ch <- prometheus.MustNewConstMetric(
			pgReplicationIsReplica,
			prometheus.GaugeValue, float64(isReplica),
		)
		return nil
	}

	row := db.QueryRowContext(ctx,
		pgReplicationQuery,
	)

	var lag float64
	var isReplica int64
	var replayAge float64
	err := row.Scan(&lag, &isReplica, &replayAge)
	if err != nil {
		return err
	}
	ch <- prometheus.MustNewConstMetric(
		pgReplicationLag,
		prometheus.GaugeValue, lag,
	)
	ch <- prometheus.MustNewConstMetric(
		pgReplicationIsReplica,
		prometheus.GaugeValue, float64(isReplica),
	)
	ch <- prometheus.MustNewConstMetric(
		pgReplicationLastReplay,
		prometheus.GaugeValue, replayAge,
	)
	return nil
}
