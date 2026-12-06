.PHONY: dev web-dev web-build build test web-test typecheck lint docker clean

dev:
	@set -eu; \
	if [ -f .env ]; then set -a; . ./.env; set +a; fi; \
	trap 'kill 0' INT TERM; \
	RELAY_DEV_MODE=$${RELAY_DEV_MODE:-true} go run ./cmd/relay & \
	npm --prefix web run dev & \
	wait

web-dev:
	npm --prefix web run dev

web-build:
	npm --prefix web run build

build: web-build
	@mkdir -p bin
	@version=$$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//'); \
	if [ -z "$$version" ]; then version=0.3.0-dev; fi; \
	commit=$$(git rev-parse --short HEAD 2>/dev/null || echo unknown); \
	build_date=$$(date -u +%Y-%m-%dT%H:%M:%SZ); \
	CGO_ENABLED=0 go build -trimpath \
		-ldflags="-s -w -X main.version=$$version -X main.commit=$$commit -X main.buildDate=$$build_date" \
		-o bin/relay ./cmd/relay

test:
	go test -race ./...

web-test:
	npm --prefix web run test -- --run

typecheck:
	npm --prefix web run typecheck

lint:
	go vet ./...

docker:
	@version=$$(git describe --tags --always --dirty 2>/dev/null | sed 's/^v//'); \
	if [ -z "$$version" ]; then version=0.3.0-dev; fi; \
	commit=$$(git rev-parse --short HEAD 2>/dev/null || echo unknown); \
	build_date=$$(date -u +%Y-%m-%dT%H:%M:%SZ); \
	podman build \
		--format docker \
		--build-arg VERSION="$$version" \
		--build-arg COMMIT="$$commit" \
		--build-arg BUILD_DATE="$$build_date" \
		-t relay:local .

clean:
	rm -rf bin web/dist
	mkdir -p web/dist
	touch web/dist/.gitkeep
