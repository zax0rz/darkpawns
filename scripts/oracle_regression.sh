#!/usr/bin/env bash
# oracle_regression.sh — full C-vs-Go scenario corpus.
#
# Usage: oracle_regression.sh [--workers N]
#
# --workers N (or ORACLE_REGRESSION_JOBS=N) sets how many scenarios run at once.
# Every worker is a separate dp-oracle-diff process on its own free ports, its
# own throwaway runtime directory, its own disposable C lib copy and its own
# Go world copy + database; scripts/oracle_regression_isolation.sh proves that
# holds before the fan-out is raised.
set -uo pipefail

repo_root=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
go_bin=${ORACLE_REGRESSION_GO:-/usr/local/go/bin/go}
oracle_bin=${DP_ORACLE_BIN:-/home/zach/darkpawns-c-oracle/bin/circle}
scenario_timeout=${ORACLE_REGRESSION_TIMEOUT:-240s}
seed=${ORACLE_REGRESSION_SEED:-1}
jobs=${ORACLE_REGRESSION_JOBS:-4}

while (($# > 0)); do
	case $1 in
	--workers)
		if (($# < 2)); then
			printf 'oracle-regression: --workers needs a count\n' >&2
			exit 2
		fi
		jobs=$2
		shift 2
		;;
	--workers=*)
		jobs=${1#--workers=}
		shift
		;;
	-h | --help)
		printf 'usage: %s [--workers N]\n' "$(basename "$0")"
		exit 0
		;;
	*)
		printf 'oracle-regression: unknown argument: %s\n' "$1" >&2
		exit 2
		;;
	esac
done

if [[ ! -x "$go_bin" ]]; then
	printf 'oracle-regression: go binary is not executable: %s\n' "$go_bin" >&2
	exit 2
fi
if [[ ! -x "$oracle_bin" ]]; then
	printf 'oracle-regression: C oracle is not executable: %s\n' "$oracle_bin" >&2
	exit 2
fi
if ! command -v timeout >/dev/null 2>&1; then
	printf 'oracle-regression: timeout(1) is required\n' >&2
	exit 2
fi

# Static scheduling cost, computed from the scenario file only (no stored
# state): steps x (1 + peers) + 20 x (restart/crash steps). Steps are the
# non-comment, non-blank lines that are not [section] headers; peers are
# the distinct named-peer setup sections. Highest cost first (the long
# scenarios start first, so the tail cannot dominate wall time), ties by
# name for determinism.
scenario_cost() {
	local file=$1
	local steps peers bounces
	steps=$(grep -vE '^[[:space:]]*(#|$|\[)' "$file" | wc -l)
	# Each peer has an oracle and a port setup section; count the name once.
	peers=$(grep -oE '^\[setup:(oracle|port):[^]]+\]' "$file" | sed -E 's/^\[setup:(oracle|port):/[/' | sort -u | wc -l)
	bounces=$(grep -cE '^<(RESTART|CRASH)>' "$file")
	echo $(( steps * (1 + peers) + 20 * bounces ))
}
mapfile -t scenarios < <(
	for f in "$repo_root"/cmd/dp-oracle-diff/scenarios/*.txt; do
		printf '%d\t%s\n' "$(scenario_cost "$f")" "${f##*/}"
	done | sort -t$'\t' -k1,1nr -k2,2 | cut -f2-
)
if [[ -n "${ORACLE_REGRESSION_SCENARIOS:-}" ]]; then
	IFS=',' read -r -a requested_scenarios <<<"$ORACLE_REGRESSION_SCENARIOS"
	scenarios=()
	for scenario in "${requested_scenarios[@]}"; do
		if [[ ! -f "$repo_root/cmd/dp-oracle-diff/scenarios/$scenario.txt" ]]; then
			printf 'oracle-regression: scenario not found: %s\n' "$scenario" >&2
			exit 2
		fi
		scenarios+=("$scenario.txt")
	done
fi
if (( ${#scenarios[@]} == 0 )); then
	printf 'oracle-regression: no scenarios found\n' >&2
	exit 2
fi
if [[ ! "$jobs" =~ ^[1-9][0-9]*$ ]]; then
	printf 'oracle-regression: ORACLE_REGRESSION_JOBS must be a positive integer: %s\n' "$jobs" >&2
	exit 2
fi

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

run_started=$(date +%s)
run_started_ns=$(date +%s%N)
# Claims runs retain every attempt, including content diffs, per seed.
if [[ -n "${ORACLE_REGRESSION_LOG_ROOT:-}" ]]; then
	mkdir -p -- "$ORACLE_REGRESSION_LOG_ROOT"
	log_dir=$(mktemp -d "$ORACLE_REGRESSION_LOG_ROOT/attempt.XXXXXX")
else
	log_dir=$(mktemp -d "${TMPDIR:-/tmp}/dp-oracle-regression.XXXXXX")
fi
result_dir="$log_dir/results"
mkdir -p -- "$result_dir"
cleanup() {
	[[ -n "${ORACLE_REGRESSION_LOG_ROOT:-}" ]] || rm -rf -- "$log_dir"
}
trap cleanup EXIT

# Build the harness and the server ONCE per corpus run. Per-scenario builds
# recompiled the server 900+ times per run — roughly half the wall time and
# repeated compile-storm memory spikes under the 4-way worker fan-out.
harness_bin="$log_dir/dp-oracle-diff"
server_bin="$log_dir/dp-server-prebuilt"
if ! "$script_dir/census_build.sh" -C "$repo_root" -o "$harness_bin" ./cmd/dp-oracle-diff; then
	printf 'oracle-regression: harness build failed\n' >&2
	exit 2
fi
if ! "$script_dir/census_build.sh" -C "$repo_root" -o "$server_bin" ./cmd/server; then
	printf 'oracle-regression: server prebuild failed\n' >&2
	exit 2
fi
export ORACLE_REGRESSION_SERVER="$server_bin"

export repo_root go_bin oracle_bin scenario_timeout seed log_dir result_dir harness_bin server_bin
# Ledger-backed expected-divergence baseline (see scripts/gen_expected_divergences.py).
# Entries cite excluded manifest rows, or blocked rows whose notes cite a filed
# divergence issue ("divergence: DP-nnnn"); divergence without a row is FAIL,
# an entry that stops diverging is STALE. Never minted from observed behavior.
export EXPECTED_DIVERGENCES_FILE="$repo_root/cmd/dp-oracle-diff/expected_divergences.tsv"
export EXPECTED_DIVERGENCE_PINS_FILE="$repo_root/cmd/dp-oracle-diff/expected_divergence_pins.tsv"

# Optional coverage dump: when ORACLE_REGRESSION_DUMP names a directory, every
# scenario leaves its normalized C blocks behind (<dir>/<scenario>.txt) for
# cmd/dp-census-coverage. Default off, so results and timing are unchanged. Run
# `make census-coverage` against the directory afterwards.
if [[ -n "${ORACLE_REGRESSION_DUMP:-}" ]]; then
	mkdir -p -- "$ORACLE_REGRESSION_DUMP" || {
		printf 'oracle-regression: cannot create dump directory: %s\n' "$ORACLE_REGRESSION_DUMP" >&2
		exit 2
	}
	export ORACLE_REGRESSION_DUMP
fi
# DP-1427: workers add --draw-parity and classify exit 5 as DRAW.
if [[ "${ORACLE_REGRESSION_DRAW_PARITY:-0}" == 1 ]]; then
	export ORACLE_REGRESSION_DRAW_PARITY
fi

printf 'oracle-regression: %d scenarios, seed=%s, timeout=%s, jobs=%s%s\n' "${#scenarios[@]}" "$seed" "$scenario_timeout" "$jobs" "${ORACLE_REGRESSION_DUMP:+ dump=$ORACLE_REGRESSION_DUMP}"
printf '%s\0' "${scenarios[@]}" | xargs -0 -n1 -P "$jobs" "$script_dir"/oracle_regression_worker.sh

# Persist the per-scenario classifications when ORACLE_REGRESSION_RESULTS
# names a file: sorted "kind<TAB>scenario" rows, so census.sh can keep them
# in the run directory (the result_dir above is inside the throwaway
# log_dir and vanishes with the trap below).
if [[ -n "${ORACLE_REGRESSION_RESULTS:-}" ]]; then
	: >"$ORACLE_REGRESSION_RESULTS"
	for scenario_file in "${scenarios[@]}"; do
		scenario=${scenario_file%.txt}
		result_file="$result_dir/$scenario"
		if [[ -s "$result_file" ]]; then
			# kind, scenario, and the worker's wall-seconds column (when the
			# worker wrote one); a missing result keeps its FAIL row.
			awk -F '\t' -v s="$scenario" '{ if (NF >= 3) printf "%s\t%s\t%s\n", $1, s, $3; else printf "%s\t%s\n", $1, s }' "$result_file"
		else
			printf 'FAIL\t%s\n' "$scenario"
		fi
	done | sort >"$ORACLE_REGRESSION_RESULTS"
fi

passed=0
expected=0
unstable=0
unpinnable=0
stale=0
failed=0
infra=0
timed_out=0
draws=0
failed_draws=0
hollow_scenarios=0
hollow_steps=0
probe_setup_refusal_scenarios=0
probe_setup_refusal_steps=0
for scenario_file in "${scenarios[@]}"; do
	scenario=${scenario_file%.txt}
	result_file="$result_dir/$scenario"
	hollow_file="$result_dir/$scenario.hollow"
	if [[ -s "$hollow_file" ]]; then
		h_count=$(cat "$hollow_file")
		if (( h_count > 0 )); then
			hollow_scenarios=$((hollow_scenarios + 1))
			hollow_steps=$((hollow_steps + h_count))
			printf 'HOLLOW %s steps=%d\n' "$scenario" "$h_count"
		fi
	fi
	psr_file="$result_dir/$scenario.probe_setup_refusals"
	if [[ -s "$psr_file" ]]; then
		p_count=$(cat "$psr_file")
		if (( p_count > 0 )); then
			probe_setup_refusal_scenarios=$((probe_setup_refusal_scenarios + 1))
			probe_setup_refusal_steps=$((probe_setup_refusal_steps + p_count))
			printf 'PROBE_SETUP_REFUSAL %s steps=%d\n' "$scenario" "$p_count"
		fi
	fi
	if [[ ! -s "$result_file" ]]; then
		failed=$((failed + 1))
		printf 'FAIL %s (no result; worker scheduling failure)\n' "$scenario" >&2
		continue
	fi
	case $(cut -f1 "$result_file") in
	PASS)
		passed=$((passed + 1))
		;;
	EXPECTED)
		expected=$((expected + 1))
		;;
	EXPECTED_UNSTABLE)
		# Ledger-backed divergence whose manifest row declares
		# stability=run-varying (e.g. the C-side accuse pointer anomaly).
		# Green, but surfaced so the standing roster stays visible.
		unstable=$((unstable + 1))
		printf 'EXPECTED_UNSTABLE %s (ledger-backed, declared run-varying)\n' "$scenario"
		;;
	UNPINNABLE)
		unpinnable=$((unpinnable + 1))
		printf 'UNPINNABLE %s (requires human clearance)\n' "$scenario" >&2
		;;
	STALE)
		stale=$((stale + 1))
		printf 'STALE %s (baseline expects divergence but scenario passed; reconcile ledger)\n' "$scenario" >&2
		;;
	TIMEOUT)
		timed_out=$((timed_out + 1))
		;;
	INFRA)
		infra=$((infra + 1))
		;;
	FAIL)
		failed=$((failed + 1))
		# A failed row can carry a draw mismatch too: content divergence exits 3
		# before the draw verdict's exit 5, so the worker records the draw
		# mismatch on the side for this counter (see write_result). Without it
		# the tally under-reports and "draw_divergent=0" can sit beside a red
		# census that had draw mismatches.
		draw_flag_file="$result_dir/$scenario.draw_divergent"
		if [[ -s "$draw_flag_file" ]] && [[ "$(cat "$draw_flag_file")" == 1 ]]; then
			failed_draws=$((failed_draws + 1))
			printf 'FAIL_DRAW %s (failing row also diverged in RNG draws)\n' "$scenario"
		fi
		;;
	DRAW)
		# Bytes matched, RNG draw streams did not (DP-1427). Reported on its own
		# line; it does not change the byte verdict or exit code.
		draws=$((draws + 1))
		printf 'DRAW %s (transcripts match; RNG draw streams diverge)\n' "$scenario"
		;;
	esac
done

run_finished=$(date +%s)
run_finished_ns=$(date +%s%N)
elapsed_ns=$((run_finished_ns - run_started_ns))
elapsed_seconds=$((elapsed_ns / 1000000000))
elapsed_remainder=$(( (elapsed_ns % 1000000000) / 1000000 ))

printf 'oracle-regression: scenarios=%d passed=%d expected=%d unpinnable=%d stale=%d failed=%d infra=%d timed_out=%d unstable=%d hollow_scenarios=%d hollow_steps=%d probe_setup_refusal_scenarios=%d probe_setup_refusal_steps=%d elapsed=%d.%03ds started=%s finished=%s\n' \
	"${#scenarios[@]}" "$passed" "$expected" "$unpinnable" "$stale" "$failed" "$infra" "$timed_out" "$unstable" "$hollow_scenarios" "$hollow_steps" "$probe_setup_refusal_scenarios" "$probe_setup_refusal_steps" "$elapsed_seconds" "$elapsed_remainder" \
	"$(date -d "@$run_started" '+%Y-%m-%dT%H:%M:%S%z')" \
	"$(date -d "@$run_finished" '+%Y-%m-%dT%H:%M:%S%z')"

if [[ "${ORACLE_REGRESSION_DRAW_PARITY:-0}" == 1 ]]; then
	# draw_divergent counts DRAW rows (bytes matched, draws did not). The new
	# field counts FAIL rows that also diverged in draws — they never reach the
	# DRAW bucket because content divergence outranks the draw verdict, and the
	# two numbers must never be added together: a row is in one or the other.
	printf 'oracle-draw-parity: scenarios=%d draw_divergent=%d draw_divergent_failed=%d\n' \
		"${#scenarios[@]}" "$draws" "$failed_draws"
fi

if (( failed != 0 )); then
	exit 1
fi
if (( stale != 0 || unpinnable != 0 )); then
	exit 2
fi
if (( infra != 0 || timed_out != 0 )); then
	exit 1
fi
