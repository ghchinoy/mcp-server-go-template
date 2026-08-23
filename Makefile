.PHONY: help build run test token docker-build docker-run deploy-cloudrun

BINARY_NAME=mcp-server
PORT ?= 8080

help:
	@echo "Available commands:"
	@echo "  make build           - Build the Go server binary"
	@echo "  make run             - Run the server locally on port $(PORT)"
	@echo "  make test            - Run all unit and integration tests"
	@echo "  make token UID=...   - Generate a 24-hour testing Bearer token"
	@echo "  make docker-build    - Build the minimal multi-stage Docker image"
	@echo "  make docker-run      - Run the Docker container locally"
	@echo "  make deploy-cloudrun - Deploy to Google Cloud Run"

build:
	go build -o bin/$(BINARY_NAME) .

run:
	PORT=$(PORT) go run .

test:
	go test -v ./...

token:
	@go run . token $(or $(UID),developer@example.com)

docker-build:
	docker build -t $(BINARY_NAME):latest .

docker-run:
	docker run --rm -p $(PORT):8080 -e PORT=8080 $(BINARY_NAME):latest

deploy-cloudrun:
	@test -n "$$GCP_PROJECT" || (echo "Error: GCP_PROJECT is not set" && exit 1)
	gcloud run deploy $(BINARY_NAME) \
		--source . \
		--project $$GCP_PROJECT \
		--region us-central1 \
		--allow-unauthenticated \
		--port 8080 \
		--memory 256Mi \
		--cpu 1 \
		--session-affinity
