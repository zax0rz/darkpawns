.PHONY: world-fidelity world-manifest expected-divergences build test run clean install test-all test-unit test-integration test-e2e test-performance test-security test-report hooks fmt check-fmt vet lint lint-fix test-parse reachability reachability-weekly scenario-coverage scenario-coverage-weekly oracle-regression oracle-regression-worker-test census-start census-wait census-status census-tool-test string-census string-census-update deadcode-ratchet deadcode-ratchet-update deadcode-ratchet-test check-ignored-go census-coverage db-migrate-build db-migrate-test function-index function-index-check

# Preserve the Go 1.26 JSON bytes in saves and GMCP (R1). Go 1.27's v2-backed
# encoding/json differs for invalid UTF-8; see the committed byte goldens.
export GOEXPERIMENT := nojsonv2

.PHONY: modernize modernize-check
# One analyzer/exclusion policy for apply and CI; RNG paths stay untouched (R3).
modernize:
	python3 scripts/modernize.py

modernize-check:
	python3 scripts/modernize.py --check

# Regenerate the port reachability report (C command table vs Go registry).
# Deterministic; output is dated by run date. See docs/port-reachability-map.md
# for the original manual methodology this mechanizes.
reachability:
	python3 scripts/gen_reachability.py

# Weekly snapshot: TSV + delta vs last week + JSONL time-series append.
# Exits non-zero if any command regressed from reachable to unreachable.
reachability-weekly:
	python3 scripts/reachability_weekly.py --commit

# Scenario coverage: which C commands the oracle suite exercises (static —
# probed != passing). Weekly form appends the JSONL time series.
scenario-coverage:
	python3 scripts/gen_scenario_coverage.py

scenario-coverage-weekly:
	python3 scripts/scenario_coverage_weekly.py --commit

# Two-directional player-facing string census. Static: it compares every string
# both trees can print, not only the ones a scenario triggers, and `--check` is
# the ratchet — a new Go string with no C source and no world-data source fails
# (R4), which is how `[ GHOST SHIP ]` and `autoexit` survived a green oracle
# run. See docs/fidelity/strings/README.md.
string-census:
	go run ./cmd/dp-string-census --check

string-census-update:
	go run ./cmd/dp-string-census --update

# Deadcode ratchet: the set of functions unreachable from every program and
# every test (whole-module deadcode -test ./...). The committed baseline
# only shrinks — a new unreachable function must be wired, deleted, or added
# to docs/cleanup/deadcode-baseline.txt with a class (d) reason (test seam,
# tooling hook). Keys are file + symbol with no position, so unrelated edits
# in a baselined file cannot fail CI. deadcode is pinned inside the script;
# the R5h controls run under deadcode-ratchet-test. Modelled on the string
# census ratchet.
deadcode-ratchet:
	scripts/deadcode-ratchet.sh

deadcode-ratchet-update:
	scripts/deadcode-ratchet.sh --update

deadcode-ratchet-test:
	scripts/test_deadcode_ratchet.sh

# Citation-backed C-to-Go function index. The C inventory also records
# uncited C routines, textual reference sites and name-only Go candidates.
function-index:
	go run ./tools/fnindex

# C-to-Go citation ratchet (R5c): new associations must be explicitly reviewed
# in the baseline, and confirmed duplicate associations can only shrink.
function-index-check:
	scripts/test_function_index_ratchet.sh

# Ignored-Go-files gate (R5h): every file `go list` refuses to compile must be
# named in scripts/check_ignored_go_files.py with the tag that justifies it. A
# file whose NAME carries a GOOS/GOARCH token — x_arm_test.go reads as
# GOARCH=arm — is dropped silently, so its tests never run and nothing fails.
check-ignored-go:
	python3 scripts/check_ignored_go_files.py

# Coverage of the C surface by the scenarios that ran. It reads an EXISTING
# census dump and never starts its own census: coverage is a claim about the
# scenarios in that dump. Produce one first, e.g.
#   ORACLE_REGRESSION_DUMP=/tmp/dp-dump make oracle-regression
#   make census-coverage CENSUS_DUMP=/tmp/dp-dump
# See docs/fidelity/strings/README.md ("Coverage").
CENSUS_DUMP ?= $(ORACLE_REGRESSION_DUMP)

census-coverage:
	go run ./cmd/dp-census-coverage --dump "$(CENSUS_DUMP)"

# Default world directory — resolve relative to this Makefile so it works
# regardless of the checkout directory name.
WORLD_DIR ?= $(dir $(abspath $(lastword $(MAKEFILE_LIST))))lib/world
WEB_DIR ?= $(dir $(abspath $(lastword $(MAKEFILE_LIST))))web/public

build:
	go build -o darkpawns ./cmd/server

test:
	go test -v ./...

test-all:
	./test.sh all
	scripts/test_census.sh
	scripts/test_deadcode_ratchet.sh
	python3 -m unittest discover -s scripts -p 'test_*.py'

# Is this tag ready to publish? Reads the census evidence kept on this machine.
# Run it before starting the publish workflow; it changes nothing.
.PHONY: release-check
release-check:
	@test -n "$(TAG)" || { echo "usage: make release-check TAG=v1.0.3"; exit 1; }
	@python3 scripts/release_check.py "$(TAG)"

test-unit:
	./test.sh unit

test-integration:
	./test.sh integration

test-e2e:
	./test.sh e2e

test-performance:
	./test.sh performance

test-security:
	./test.sh security

test-report:
	./test.sh report

run: build
	./darkpawns -world "$(WORLD_DIR)" -web "$(WEB_DIR)"

# A parse-only mode (validate the world files without booting) would be useful,
# and the setup wizard wants it as a "check my world" step, but the flag it needs
# does not exist in cmd/server: a target here would just exit 2 on an unknown
# flag. Removed rather than left broken. See `test-parse` for parser tests.

clean:
	rm -f darkpawns
	rm -f coverage.txt

install:
	go mod tidy
	go mod download

# Development helpers

# Install git hooks (pre-push runs gofumpt so CI's format check can't surprise
# you). Also installs gofumpt if it's missing. Run once per clone.
hooks:
	@command -v gofumpt >/dev/null 2>&1 || test -x "$$(go env GOPATH)/bin/gofumpt" || go install mvdan.cc/gofumpt@latest
	git config core.hooksPath .githooks
	@echo "git hooks enabled (core.hooksPath=.githooks); pre-push enforces gofumpt."

fmt:
	gofumpt -w .

check-fmt:
	@test -z "$$(gofumpt -l .)" || (echo "Files need gofumpt. Run: gofumpt -w ." && gofumpt -l . && exit 1)

.PHONY: fidelity-depth fidelity-units
UNIT_OUT ?= $(HOME)/Archives/darkpawns/oracle-runs/$(shell date +%F)/dp-1371-units-$(shell date +%H%M%S)
fidelity-units:
	python3 scripts/fidelity_units.py --out "$(if $(OUT),$(OUT),$(UNIT_OUT))" $(if $(UNIT_ROOT),--root "$(UNIT_ROOT)")

fidelity-depth:
	python3 scripts/gen_fidelity_depth.py --self-test
	python3 scripts/gen_fidelity_depth.py
	python3 scripts/spell_matrix.py --self-test
	python3 scripts/spell_matrix.py
	python3 scripts/surface_map.py --self-test
	python3 scripts/surface_map.py
	python3 scripts/shop_surface.py --self-test
	python3 scripts/shop_surface.py
	python3 scripts/check_position_literals.py --self-test
	python3 scripts/check_position_literals.py

# Full C-vs-Go scenario regression. The per-scenario timeout is deliberately
# generous for loaded boxes; timeout-kills are reported separately from
# content failures so infrastructure cannot masquerade as a fidelity diff.
# lib/world must be the C oracle's world data byte for byte, except rows in
# docs/fidelity/world-exceptions.tsv (DP-1333). world-manifest regenerates the
# hash manifest from a local C oracle checkout.
world-fidelity:
	python3 scripts/world_fidelity.py

world-manifest:
	DP_ORACLE_ROOT=$${DP_ORACLE_ROOT:-/home/zach/darkpawns-c-oracle} python3 scripts/world_fidelity.py --write

expected-divergences:
	python3 scripts/gen_expected_divergences.py

expected-divergence-pins:
	DP_ORACLE_BIN=$${DP_ORACLE_BIN:-/home/zach/darkpawns-c-oracle/bin/circle} python3 scripts/pin_expected_divergences.py

expected-divergences-check: expected-divergences
	@git diff --exit-code -- cmd/dp-oracle-diff/expected_divergences.tsv \
		|| (echo "expected_divergences.tsv is stale; run make expected-divergences and commit" && exit 1)
	@python3 scripts/gen_expected_divergences.py --check-pins

oracle-regression:
	ORACLE_REGRESSION_GO=$${ORACLE_REGRESSION_GO:-/usr/local/go/bin/go} \
	DP_ORACLE_BIN=$${DP_ORACLE_BIN:-/home/zach/darkpawns-c-oracle/bin/circle} \
	ORACLE_REGRESSION_TIMEOUT=$${ORACLE_REGRESSION_TIMEOUT:-240s} \
	ORACLE_REGRESSION_SEED=$${ORACLE_REGRESSION_SEED:-1} \
	ORACLE_REGRESSION_JOBS=$${ORACLE_REGRESSION_JOBS:-4} \
			scripts/oracle_regression.sh

oracle-regression-worker-test:
	scripts/test_oracle_regression_worker.sh

# Census tooling: start (returns at once), wait (blocks <=9 min, one line),
# status (immediate). See scripts/census.sh.
census-start:
	scripts/census.sh start --name $${CENSUS_NAME:?CENSUS_NAME=<run-name> is required}

census-wait:
	scripts/census.sh wait --run "$${CENSUS_RUN:?CENSUS_RUN=<returned-run-directory> is required}"

census-status:
	scripts/census.sh status --run "$${CENSUS_RUN:?CENSUS_RUN=<returned-run-directory> is required}"

census-tool-test:
	scripts/test_census.sh

# Prove the fan-out's per-worker isolation before raising --workers. Runs N
# harness processes concurrently and checks, from /proc, that every worker has
# its own ports, disposable C lib copy, Go world copy and database, and that no
# engine process or scratch directory survives. See
# scripts/oracle_regression_isolation.sh.
ORACLE_ISOLATION_WORKERS ?= 36
oracle-regression-isolation:
	ORACLE_REGRESSION_GO=$${ORACLE_REGRESSION_GO:-/usr/local/go/bin/go} \
	DP_ORACLE_BIN=$${DP_ORACLE_BIN:-/home/zach/darkpawns-c-oracle/bin/circle} \
		scripts/oracle_regression_isolation.sh --workers $(ORACLE_ISOLATION_WORKERS)

# ---------------------------------------------------------------------------
# tools/db-migrate — the operator-only PostgreSQL -> SQLite conversion bridge.
#
# It is a separate Go module, on purpose: it needs lib/pq while production
# PostgreSQL stays the rollback authority, and the shipped runtime must not. The
# root module's `go build ./...` and `go test ./...` never see it, so these two
# targets are how it is built and proven. `make db-migrate-test` needs a
# disposable PostgreSQL database; see tools/db-migrate/README.md.
# ---------------------------------------------------------------------------
db-migrate-build:
	cd tools/db-migrate && go build ./...

db-migrate-test:
	cd tools/db-migrate && go vet ./... && go test ./... -count=1

vet:
	go vet ./...

lint: check-fmt vet
	golangci-lint run ./...

lint-fix:
	golangci-lint run --fix ./...

# Testing with actual world files
test-parse:
	go test -v ./pkg/parser

# DEPLOY_USER and DEPLOY_HOST have no defaults on purpose: the ifndef guards
# in deploy-site below must fire when they are unset, otherwise a bare
# `make deploy-site` silently targets a hardcoded host as root (DP-785).
#
# DEPLOY_PATH is the website docroot Caddy serves from on prod. The historical
# path remains `/srv/darkpawns/`; the directory name does not select the generator.
# The Go binary's
# `-web /opt/darkpawns/web` is a separate legacy client, NOT what /play uses.
# The prod host needs `rsync` installed (apt-get install rsync).
DEPLOY_PATH ?= /srv/darkpawns/

# Website commands
.PHONY: parse-world-json build-site deploy-site new-post voice-lint test-voice-lint test-markdown test-play test-colorize content-inventory check-content-inventory check-wordmark generate-caddy-redirects site-check media media-check

# Rebuild docs/README screenshots and recordings from disposable admin, game,
# Mudlet, and portable CLI fixtures; the scripts clean up only their own PIDs.
media:
	bash scripts/bootstrap_media_deps.sh
	python3 scripts/media_pipeline.py

# Advisory freshness check: UI changes warn in CI and locally, never block it.
media-check:
	python3 scripts/media_check.py

voice-lint:
	python3 website-astro/scripts/voice_lint.py

test-voice-lint:
	python3 -m unittest website-astro/scripts/test_voice_lint.py

content-inventory:
	python3 website-astro/scripts/content_inventory.py

check-content-inventory:
	python3 website-astro/scripts/content_inventory.py --check

check-wordmark:
	python3 scripts/check_wordmark.py

check-palette:
	python3 -m unittest scripts/test_check_palette.py
	python3 scripts/check_palette.py

generate-caddy-redirects:
	python3 website-astro/scripts/caddy_redirects.py

.PHONY: test-search
test-search:
	cd website-astro && npm run test:search

test-markdown:
	cd website-astro && npm run test:markdown

# The /play sign-in guide must recognize every question the original asks.
test-play:
	cd website-astro && npm run test:play

# The log colorizer reproduces the colour the C server gave each message. One
# test per rule, each asserting the `color` level the C gates it on.
test-colorize:
	cd website-astro && npm run test:colorize

site-check: voice-lint test-voice-lint test-markdown test-play test-colorize test-search check-content-inventory check-wordmark check-palette check-world-vnums
	cd website-astro && npm run build

# The site's world data must hold exactly the vnums pkg/parser loads from each
# lib/world/<kind>/index (website/scripts/test_world_index.py).
check-world-vnums:
	python3 -m unittest website/scripts/test_world_index.py

parse-world-json:
	python3 website/scripts/parse_world.py
	python3 scripts/precompute_map.py
	python3 website/scripts/parse_db.py
	# build_routes.py reads database.json (shops, guards, spawns).
	python3 website/scripts/build_routes.py
	python3 website/scripts/precompute_graph.py
	python3 website/scripts/unloaded_world.py

build-site: parse-world-json site-check generate-caddy-redirects check-generated

# The search index is built from the site's own content, so CI can check it.
.PHONY: check-search-index check-generated
check-search-index:
	python3 website-astro/scripts/gen_search_index.py
	@git diff --exit-code --stat -- website/static/data/search-index.json || { echo "check-search-index: the committed search index is out of date; commit the regenerated file"; exit 1; }

# Run after parse-world-json, a site build and generate-caddy-redirects, as
# build-site does: anything they changed was committed stale.
check-generated:
	@git diff --exit-code --stat -- website/static/map website/static/data website-astro/src/data website/deploy/redirects.caddy || { echo "check-generated: committed files no longer match their source; commit the regenerated files"; exit 1; }

# Create a dated blog post:
#   make new-post TITLE=my-headline
# Writes website-astro/src/content/blog/my-headline.md as a draft. Fill in the
# description and the source line before setting draft to false; the collection
# schema fails the build if either is missing.
new-post:
	@test -n "$(TITLE)" || { echo "usage: make new-post TITLE=my-headline"; exit 1; }
	@printf -- '---\ntitle: ""\ndate: %s\ndescription: ""\ndraft: true\ntextKind: "original"\nsource: ""\nvoiceLayer: "mythic-admin"\n---\n\n' \
	  "$$(date +%Y-%m-%dT%H:%M:%S)" > website-astro/src/content/blog/$(TITLE).md
	@echo "created website-astro/src/content/blog/$(TITLE).md"

deploy-site: build-site
ifndef DEPLOY_USER
	$(error DEPLOY_USER is not set)
endif
ifndef DEPLOY_HOST
	$(error DEPLOY_HOST is not set)
endif
	sh scripts/check_install_entry_release.sh
	sh scripts/check_download_release.sh
	rsync -avz --delete website-astro/dist/ $(DEPLOY_USER)@$(DEPLOY_HOST):$(DEPLOY_PATH)

.DEFAULT_GOAL := build

# Unsigned portable development artifacts; needs GoReleaser v2.18.3 + Go/Node/Python.
.PHONY: portable-snapshot
portable-snapshot:
	goreleaser release --snapshot --clean --skip=homebrew,scoop,winget,docker

.PHONY: admin-api
# Generate the console contract from the registered Huma operations, offline.
# ADMIN_OPENAPI_URL=http://localhost:4350/api/openapi.json uses a running server.
admin-api:
	cd admin-ui && node scripts/generate-api.mjs
