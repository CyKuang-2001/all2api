.PHONY: fmt test vet build docker

fmt:
	go fmt ./...

test:
	go test ./...

vet:
	go vet ./...

build:
	go build -o bin/all2api ./cmd/all2api

docker:
	docker compose build
