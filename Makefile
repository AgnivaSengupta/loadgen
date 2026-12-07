.PHONY: build test serve demo tui clean
build:
	go build -trimpath -ldflags "-s -w" -o bin/loadgen ./cmd/loadgen
test:
	go vet ./... && go test -race ./...
serve: build
	./bin/loadgen serve
demo: build
	./bin/loadgen run examples/shop-mix.json -d 10s
tui: build
	./bin/loadgen tui examples/shop-mix.json
clean:
	rm -rf bin dist
