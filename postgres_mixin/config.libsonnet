{
  _config+:: {
    dbNameFilter: 'datname!~"template.*"',
    postgresExporterSelector: '',
    connectionRecordingPrefix: '',
    groupLabels: if self.enableMultiCluster then ['job', 'cluster'] else ['job'],
    instanceLabels: ['instance', 'server'],
    enableMultiCluster: false,
  },
}
