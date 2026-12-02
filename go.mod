module github.com/tiennm99dev/mtplay

go 1.26.0

require (
	// Untagged on purpose: v1.5.3, the latest release, has GO-2026-6278 (weak
	// PRNG for the mask key), fixed only after it (govulncheck: fixed in
	// v1.5.4-0.20240701034025-d67f41855da4). Move to the next tagged release
	// once one ships.
	github.com/gorilla/websocket v1.5.4-0.20250319132907-e064f32e3674
	google.golang.org/protobuf v1.36.12
)

require github.com/bufbuild/protocompile v0.14.1

require (
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sync v0.8.0 // indirect
)

ignore ./template/client/node_modules
