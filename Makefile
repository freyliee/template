SHELL := /bin/bash
PROTOC ?= protoc

.PHONY: run migrate migrate-down generate build test test-integration lint

run:
	set -a; source .env.example; if [ -f .env ]; then source .env; fi; set +a; go run ./cmd/trip-service

migrate:
	set -a; source .env.example; if [ -f .env ]; then source .env; fi; set +a; go tool goose -dir migrations postgres "$$DATABASE_URL" up

migrate-down:
	set -a; source .env.example; if [ -f .env ]; then source .env; fi; set +a; go tool goose -dir migrations postgres "$$DATABASE_URL" down

generate:
	go tool oapi-codegen -config oapi-codegen.yaml contracts/openapi/trip-service.openapi.yaml
	set -e; plugins=$$(mktemp -d); trap 'rm -f "$$plugins/protoc-gen-go" "$$plugins/protoc-gen-go-grpc"; rmdir "$$plugins"' EXIT; \
	GOBIN="$$plugins" go install google.golang.org/protobuf/cmd/protoc-gen-go google.golang.org/grpc/cmd/protoc-gen-go-grpc; \
	$(PROTOC) -I contracts/proto --plugin=protoc-gen-go="$$plugins/protoc-gen-go" --plugin=protoc-gen-go-grpc="$$plugins/protoc-gen-go-grpc" --go_out=internal/generated --go_opt=paths=source_relative --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative contracts/proto/trip/v1/trip_service.proto contracts/proto/push/v1/push.proto
	go generate ./internal/...

build:
	go build ./...

test:
	go test -race -count=2 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out
test-integration:
	set -a; source .env.example; if [ -f .env ]; then source .env; fi; set +a; go test -race -count=2 -tags=integration ./internal/repository/... ./internal/container/...
lint:
	golangci-lint run
