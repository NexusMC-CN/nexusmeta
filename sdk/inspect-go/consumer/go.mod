module example.com/nexusmeta-inspect-go-consumer

go 1.25.0

toolchain go1.27.4

require github.com/NexusMC-CN/nexusmeta/sdk/inspect-go v0.0.0

require (
	github.com/pelletier/go-toml/v2 v2.4.3 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
)

replace github.com/NexusMC-CN/nexusmeta/sdk/inspect-go => ..
