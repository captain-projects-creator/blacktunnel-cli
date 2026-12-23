module github.com/blacktunnel/cli

go 1.27.5

require (
	github.com/blacktunnel/gateway v0.0.0
	github.com/coder/websocket v1.8.17
	github.com/hashicorp/yamux v0.1.2
	golang.org/x/term v0.49.0
)

require golang.org/x/sys v0.51.0 // indirect

replace github.com/blacktunnel/gateway => ../gateway
