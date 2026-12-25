module openttdadmin

go 1.26.0

require (
	github.com/coder/websocket v1.8.17
	github.com/go-sql-driver/mysql v1.11.0
	golang.org/x/crypto v0.62.0
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace (
	filippo.io/edwards25519 => ./third_party/edwards25519
	github.com/coder/websocket => ./third_party/websocket
	github.com/go-sql-driver/mysql => ./third_party/mysql
	github.com/klauspost/compress => ./third_party/compress
	golang.org/x/crypto => ./third_party/crypto
	golang.org/x/sys => ./third_party/sys
)
