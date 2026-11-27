// This file only keeps the Go toolchain out of web/: npm packages in node_modules can ship
// Go sources, which `go test ./...` and the linters would otherwise pick up.
module github.com/alekseibaryshnikov/money-money/web
