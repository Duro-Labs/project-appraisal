.PHONY: types web build test e2e check

types:
	go tool tygo generate

web: types
	cd web && npm ci && npm run build

build: web
	go build -o appraisal ./cmd/appraisal

test:
	go vet ./... && go test ./...
	cd agent-inventory && go vet ./... && go test ./...
	cd web && npm test

e2e:
	cd web && npm ci && npx playwright install chromium && npm run e2e

check: web
	@test -z "$$(git status --porcelain -- internal/web/dist web/src/api/types.ts)" || { git status --short -- internal/web/dist web/src/api/types.ts; echo "generated files are stale: commit the output of make web"; exit 1; }
