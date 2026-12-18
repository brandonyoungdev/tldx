.PHONY: modernize modernize-fix modernize-check tapes coverage coverage-html bench registries packages

MODERNIZE_CMD = go run golang.org/x/tools/go/analysis/passes/modernize/cmd/modernize@v0.54.0

modernize: modernize-fix

modernize-fix:
	@echo "Running modernize with -fix..."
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

BENCH_REPORT ?=
bench:
	TLDX_BENCH_REPORT="$(BENCH_REPORT)" go test ./internal/resolver -run TestSimulatedSpeed -count=1 -v

# Takes over ten minutes.
registries:
	go generate ./internal/registry

packages:
	@test -n "$(VERSION)" || { echo "usage: make packages VERSION=1.6.1"; exit 1; }
	rm -rf dist/packages
	mkdir -p dist/packages/assets dist/packages/tgz
	gh release download "v$(VERSION)" --repo brandonyoungdev/tldx --dir dist/packages/assets
	python3 packaging/build.py --version "$(VERSION)" --assets dist/packages/assets --out dist/packages
	cd dist/packages && for dir in npm/*/; do npm pack --silent --pack-destination tgz "./$$dir" || exit 1; done
