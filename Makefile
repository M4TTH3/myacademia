# SQLite is pure Go, so cgo is never needed.
export CGO_ENABLED := 0

.PHONY: build vet test check run docker sample web web-check

build:
	go build -o bin/academia ./cmd/academia

vet:
	go vet ./...

test:
	go test ./...

# Go only. The tests serve testdata/frontend, so no Node is needed.
check: vet test
	go build ./...

# Install from the lockfile without install scripts, check, build web/dist. Needs Node 26.
web:
	cd web && npm ci --ignore-scripts && npm run check && npm run build

web-check:
	cd web && npm run check

# Needs ACADEMIA_USERNAME, ACADEMIA_PASSWORD and a built frontend.
run: build
	./bin/academia -plain-http -data ./data -frontend ./web/dist

docker:
	docker build -t myacademia .

# Copies the sample vault into an empty data/vault. A lone .jj counts as empty.
sample:
	@if [ -n "$$(ls -A data/vault 2>/dev/null | grep -vx '.jj')" ]; then \
		echo "data/vault is not empty; leaving it alone" >&2; exit 1; \
	fi
	install -d -m 700 data data/vault
	cp -R testdata/sample-vault/. data/vault/
	@echo "sample vault copied into data/vault"
