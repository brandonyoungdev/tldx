.PHONY: modernize modernize-fix modernize-check tapes coverage coverage-html packages

MODERNIZE_CMD = go run golang.org/x/tools/gopls/internal/analysis/modernize/cmd/modernize@v0.18.1

modernize: modernize-fix

modernize-fix:
	@echo "Running gopls modernize with -fix..."
	$(MODERNIZE_CMD) -test -fix ./...

modernize-check:
	@echo "Checking if code needs modernization..."
	$(MODERNIZE_CMD) -test ./...

tapes:
	for tape in tapes/*.tape; do \
		echo "Running $$tape"; \
		vhs "$$tape"; \
	done

coverage:
	go test ./... -coverprofile=coverage.out -covermode=atomic
	go tool cover -func=coverage.out

coverage-html: coverage
	go tool cover -html=coverage.out

# Build the npm and PyPI packages for an existing release. Publishes nothing.
#   make packages VERSION=1.6.1
packages:
	@test -n "$(VERSION)" || { echo "usage: make packages VERSION=1.6.1"; exit 1; }
	rm -rf dist/packages
	mkdir -p dist/packages/assets dist/packages/tgz
	gh release download "v$(VERSION)" --repo brandonyoungdev/tldx --dir dist/packages/assets
	python3 packaging/build.py --version "$(VERSION)" --assets dist/packages/assets --out dist/packages
	cd dist/packages && for dir in npm/*/; do npm pack --silent --pack-destination tgz "./$$dir" || exit 1; done
