module github.com/yacineoualid/innkeeper

go 1.27

toolchain go1.27.4

// pnpm creates node_modules folders under web/; some npm packages ship .go files.
ignore node_modules

require (
	connectrpc.com/connect/v2 v2.0.2
	google.golang.org/protobuf v1.36.12
)
