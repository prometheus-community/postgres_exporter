(import 'mixin.libsonnet') + {
  _config+:: {
    connectionRecordingPrefix: 'east',
    postgresExporterSelector: 'region="east"',
    enableMultiCluster: true,
  },
}
