module github.com/PanPakaPancake/DaemonicaRMM/poc/f-load

go 1.26.0

require (
	github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context v0.0.0
	github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server v0.0.0
	github.com/PanPakaPancake/DaemonicaRMM/poc/c-e2e v0.0.0-00010101000000-000000000000
	github.com/jackc/pgx/v5 v5.13.0
	github.com/pressly/goose/v3 v3.30.2
	google.golang.org/grpc v1.85.0
)

require (
	github.com/PanPakaPancake/DaemonicaRMM/poc/c-job-queue v0.0.0 // indirect
	github.com/coder/websocket v1.8.15 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.3 // indirect
	github.com/mfridman/interpolate v0.2.0 // indirect
	go.uber.org/multierr v1.11.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261110000943-09e21b237f2c // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)

replace (
	github.com/PanPakaPancake/DaemonicaRMM/poc/a-tenant-context => ../a-tenant-context
	github.com/PanPakaPancake/DaemonicaRMM/poc/b-agent-comm/server => ../b-agent-comm/server
	github.com/PanPakaPancake/DaemonicaRMM/poc/c-e2e => ../c-e2e
	github.com/PanPakaPancake/DaemonicaRMM/poc/c-job-queue => ../c-job-queue
)
