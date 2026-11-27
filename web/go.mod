// Fences the Go toolchain out of web/. Some npm packages ship Go sources (flatted
// does), and without a module boundary `go test ./...` and golangci-lint at the
// repository root would pick them up from web/node_modules. A nested go.mod ends
// the root module's `./...` at this directory. There is no Go code in web/.
module composer-web

go 1.27
