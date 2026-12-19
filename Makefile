-include .env
export

.PHONY: run build lint test test-integration generate migrate migrate-down env-check

run:
	go run ./cmd/trip-service

build:
	go build -o bin/trip-service ./cmd/trip-service

lint:
	golangci-lint run

test:
	go test -race -cover ./...

test-integration:
	go test -race -tags=integration ./internal/repository/... ./internal/consumer/... ./internal/container/... ./internal/infra/kafka/...

generate:
	@mkdir -p internal/generated
	go generate ./...
	go tool oapi-codegen -generate types,chi-server -package api \
	  -include-operation-ids createTrip,getTrip,finishTrip,health,ready,createTripPosition,listTripPositions \
	  -o internal/generated/api.gen.go \
	  contracts/openapi/trip-service.openapi.yaml
	go install tool
	PATH="$$(go env GOPATH)/bin:$$PATH" protoc \
	  --go_out=internal/generated --go_opt=paths=source_relative \
	  --go-grpc_out=internal/generated --go-grpc_opt=paths=source_relative \
	  -I contracts/proto \
	  contracts/proto/trip/v1/trip_service.proto \
	  contracts/proto/push/v1/push.proto

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down
env-check:
	bash scripts/check-environment.sh
