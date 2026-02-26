.PHONY: build run install clean

build:
	go build -o bin/ktop ./cmd/ktop

run:
	go run ./cmd/ktop

install:
	go install ./cmd/ktop

clean:
	rm -rf bin/
