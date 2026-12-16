module github.com/apiarytech/honeycomb/connectors/plc4x

go 1.27.3

require (
	github.com/apache/plc4x/plc4go v0.0.0-20261012073005-2b1095c45dbc
	github.com/apiarytech/honeycomb v0.4.0
	github.com/apiarytech/royaljelly v0.4.0
	github.com/apiarytech/waggle v0.0.0-20261213040322-fc3dc906710e
)

require (
	github.com/fatih/color v1.19.0 // indirect
	github.com/mattn/go-colorable v0.1.15 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/rs/zerolog v1.35.1 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// Develop against the honeycomb checkout in this repository.
replace github.com/apiarytech/honeycomb => ../..

replace github.com/apache/plc4x/plc4go => github.com/apiarytech/plc4x/plc4go v0.0.0-20261216191827-264fbab3fd77
