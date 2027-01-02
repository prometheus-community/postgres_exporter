# Postgres Mixin

_This is a work in progress. We aim for it to become a good role model for alerts
and dashboards eventually, but it is not quite there yet._

The Postgres Mixin is a set of configurable, reusable, and extensible alerts and
dashboards based on the metrics exported by the Postgres Exporter. The mixin creates
recording and alerting rules for Prometheus and suitable dashboard descriptions
for Grafana.

On PostgreSQL 17 and later, the `PostgresTooManyCheckpointsRequested` alert needs
the `stat_checkpointer` collector, which is disabled by default. Enable it with
`--collector.stat_checkpointer`.

To use them, you need to have `mixtool` and `jsonnetfmt` installed. If you
have a working Go development environment, it's easiest to run the following:
```bash
$ go install github.com/monitoring-mixins/mixtool/cmd/mixtool@latest
$ go install github.com/google/go-jsonnet/cmd/jsonnetfmt@latest
```

If not already set, you may also need to set your path appropriately:
```bash
$ PATH=$PATH:$(go env GOPATH)/bin
```

Run `make build` to generate `alerts.yaml` and the Grafana dashboards.
By default the connection alerts query exporter metrics directly.

### Optional connection recordings

Set `_config.connectionRecordingPrefix` to a nonempty metric name prefix
such as `east`. Use a distinct prefix for each deployment sharing Prometheus,
especially when different exporter selectors produce the same grouping labels.
See [connections.jsonnet](connections.jsonnet) for a multi-cluster example.

Load the entire generated `PostgreSQL` group in `alerts.yaml`. Its first two
rules compute the total activity and the maximum minus reserved connections
once per evaluation for both `PostgreSQLHighConnections` and
`PostgreSQLMaxConnectionsReached`. Keeping the counts separate preserves the
connection count in alert annotations. This stores two additional series per
fully populated group and leaves exporter scrape load unchanged.

To generate and test the example from this directory:

```bash
mixtool generate all connections.jsonnet
promtool test rules connections.test.yaml
```

To run the alert tests, install `jsonnet` and `promtool` and run `make test`
from this directory. On Ubuntu, the `prometheus` package includes `promtool`.

For more advanced uses of mixins, see
https://github.com/monitoring-mixins/docs.
