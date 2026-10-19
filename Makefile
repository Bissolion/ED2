.PHONY: build test test-short bench vet clean all

all: vet build test

build:
	go build -o bin/ed2 ./cmd/ed2
	go build -o bin/ed2gen ./cmd/ed2gen
	go build -o bin/ed2bench ./cmd/ed2bench

vet:
	gofmt -l . | (! grep .)
	go vet ./...

test:
	go test ./...

test-short:
	go test -short -race ./...

bench: build
	bin/ed2bench --seed 42 | tee docs/bench-results.md

clean:
	rm -rf bin
