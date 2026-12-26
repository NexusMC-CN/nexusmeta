module github.com/NexusMC-CN/nexusmeta/sdk/inspect-rs/go

go 1.25.0

toolchain go1.27.4

require (
	github.com/NexusMC-CN/nexusmeta/sdk/inspect-go v0.0.0
	github.com/ihciah/rust2go v0.0.0-20261005011536-7f583ea205aa
)

require (
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
)

replace github.com/NexusMC-CN/nexusmeta/sdk/inspect-go => ../../inspect-go
