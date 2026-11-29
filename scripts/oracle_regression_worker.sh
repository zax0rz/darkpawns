#!/usr/bin/env bash
# oracle_regression_worker.sh — per-scenario worker for scripts/oracle_regression.sh.
# Invoked by xargs as: oracle_regression_worker.sh <scenario-file-name>
# Shared state arrives via exported variables (repo_root, harness_bin, oracle_bin,
# scenario_timeout, seed, log_dir, result_dir). Every scenario gets at most three
# process attempts: recovery and content confirmation share one budget.
set -u

# Every full/targeted, claims and combined path enters the same host budget.
# The permit covers all attempts and is acquired before any fixtures or engines.
if [[ -n "${CENSUS_RUN_DIR:-}" && "${CENSUS_LEASED:-0}" != 1 ]]; then
 exec python3 "$(dirname -- "${BASH_SOURCE[0]}")/census_budget.py" exec worker -- "$0" "$@"
fi

main() {
	local scenario_file=$1
	local scenario=${scenario_file%.txt}
	local max_attempts=3
	local attempt=0
	local attempt_status=0
	local attempt_log
	local started_at
	started_at=$(date +%s)
	local in_baseline=0
	local declared_unstable=0
	local pins_file=${EXPECTED_DIVERGENCE_PINS_FILE:-}
	local fingerprint_dir="$log_dir/$scenario.fingerprints"
	local fingerprint_file
	local -a content_attempts=()
	local draw_attempts=0

	mkdir -p -- "$fingerprint_dir"
	if [[ -n "${EXPECTED_DIVERGENCES_FILE:-}" && -f "$EXPECTED_DIVERGENCES_FILE" ]] \
		&& awk -F '\t' -v s="$scenario" '$1 == s { found = 1 } END { exit !found }' "$EXPECTED_DIVERGENCES_FILE"; then
		in_baseline=1
	fi
	# A manifest-declared run-varying divergence (stability=run-varying in the
	# generated ledger): its shape differs every run by nature, so the census
	# accepts it as EXPECTED_UNSTABLE instead of demanding an impossible pin.
	if [[ -n "${EXPECTED_DIVERGENCES_FILE:-}" && -f "$EXPECTED_DIVERGENCES_FILE" ]] \
		&& awk -F '\t' -v s="$scenario" '$1 == s && $5 == "run-varying" { unstable = 1 } END { exit !unstable }' "$EXPECTED_DIVERGENCES_FILE"; then
		declared_unstable=1
	fi

	write_result() {
		local kind=$1
		local status=${2:-}
		# The third column is this worker's wall seconds (status, when
		# present, keeps its place as column 4): census.sh persists it for
		# later scheduling tuning.
		local elapsed=$(( $(date +%s) - started_at ))
		local hollow=0
		local probe_setup_refusals=0
		# A content FAIL can carry a draw mismatch too: --draw-parity still
		# runs and prints its own verdict, but exit 3 (content) outranks exit 5
		# (draws), so the row lands on FAIL and the aggregate would never see
		# the mismatch. Record it beside the result for every kind, so the
		# summary can count failing rows that also diverged in draws.
		local draw_divergent=0
		if [[ -n "${attempt_log:-}" && -f "$attempt_log" ]]; then
			hollow=$(awk -F '[=\t]' '/^hollow-prompt-steps\tcount=/ { val = $3 } END { print (val == "" ? 0 : val) }' "$attempt_log")
			probe_setup_refusals=$(awk -F '[=\t]' '/^probe-setup-refusals\tcount=/ { val = $3 } END { print (val == "" ? 0 : val) }' "$attempt_log")
			if grep -q $'^draw-parity\tMISMATCH' "$attempt_log"; then
				draw_divergent=1
			fi
		fi
		printf '%s\n' "$hollow" >"$result_dir/$scenario.hollow"
		printf '%s\n' "$probe_setup_refusals" >"$result_dir/$scenario.probe_setup_refusals"
		printf '%s\n' "$draw_divergent" >"$result_dir/$scenario.draw_divergent"
		if [[ -n "$status" ]]; then
			printf '%s\t%s\t%s\t%s\n' "$kind" "$scenario" "$elapsed" "$status" >"$result_dir/$scenario"
		else
			printf '%s\t%s\t%s\n' "$kind" "$scenario" "$elapsed" >"$result_dir/$scenario"
		fi
	}

	is_timeout() {
		case $1 in
		124|137|143) return 0 ;;
		*) return 1 ;;
		esac
	}

	has_infra_signature() {
		# Infrastructure-shaped attempts are retried, never recorded as content.
		# "did not accept connections ... within" is dialWhenReady's readiness
		# timeout: under a wide fan-out a server can lose the port race with 35
		# other boots, and that is a scheduling accident, not a transcript diff.
		# A listener boot failure is the same accident one step earlier: the Go
		# server logs "Telnet listener failed: ... bind: address already in use"
		# (RO-016; it was scored FAIL before this), and C's perror prints
		# "SYSERR: bind" (comm.c:357). Either engine failing to bind must reach
		# the retry path, because FAIL is never retried.
		# The two no-persistence lines (cmd/server/main.go:556, :559) are the
		# same class: the run may not compare without a player store, and
		# dp-oracle-diff's requirePersistence names the marker in its error.
		grep -Eq 'listener ownership|exited before readiness|did not log .*within|did not accept connections .* within|: EOF|connection (reset|closed)|Telnet listener failed|address already in use|SYSERR: bind|refusing logins without persistence|explicitly running without persistence' "$1"
	}

	run_attempt() {
		attempt=$((attempt + 1))
		attempt_log="$log_dir/$scenario.attempt$attempt.log"
		local -a dump_args=()
		if [[ "${ORACLE_REGRESSION_DRAW_PARITY:-0}" == 1 ]]; then
			dump_args+=(--draw-parity)
		fi
		if [[ -n "${ORACLE_REGRESSION_DUMP:-}" ]]; then
			# One file per scenario, overwritten by a retry: the dump records what
			# C printed, and the last attempt is the run of record.
			dump_args+=(--dump-oracle "$ORACLE_REGRESSION_DUMP")
		fi
		(
			cd "$repo_root" || exit 125
			timeout --foreground --signal=TERM --kill-after=10s "$scenario_timeout" \
				env DP_ORACLE_BIN="$oracle_bin" DP_ORACLE_EVIDENCE_ROOT="$log_dir" DP_ORACLE_EVIDENCE="$scenario.capture$attempt" "$harness_bin" \
				--scenario "$scenario" --seed "$seed" "${dump_args[@]}"
		) >"$attempt_log" 2>&1
		attempt_status=$?
	}

	write_success() {
		if [[ $in_baseline -eq 1 && $declared_unstable -eq 1 ]]; then
			# A run-varying divergence can pass any given run; one clean run is
			# not ledger reconciliation, so STALE is reserved for pinned
			# divergences that stop diverging (DP-1456 follow-up).
			write_result EXPECTED_UNSTABLE
			printf 'EXPECTED_UNSTABLE %s (ledger-backed run-varying divergence; this run compared clean)\n' "$scenario"
		elif [[ $in_baseline -eq 1 ]]; then
			write_result STALE
			printf 'STALE %s (baseline expects divergence; ledger reconciliation needed)\n' "$scenario"
		elif ((${#content_attempts[@]} != 0)); then
			# A successful content attempt after a divergent one is flaky-red, not
			# proof that the non-baselined divergence was harmless.
			write_result INFRA 3
			printf 'INFRA %s (divergence did not reproduce on content attempt)\n' "$scenario" >&2
		elif ((draw_attempts != 0)); then
			# The same rule for DP-1427 draw divergence: a clean attempt after a
			# draw-divergent one is a flaky run, not a pass.
			write_result INFRA 5
			printf 'INFRA %s (draw divergence did not reproduce)\n' "$scenario" >&2
		else
			write_result PASS
			printf 'PASS %s\n' "$scenario"
		fi
	}

	extract_fingerprints() {
		local input=$1
		local output=$2
		local raw="$output.raw"
		# A scenario may repeat a probe line verbatim (the string editor
		# repeats "@", look targets repeat, and so on), so one label can
		# legitimately appear more than once -- and the repeats' shapes can
		# permute across runs. Suffixing repeats by encounter order then
		# compared equal multisets as different files (DP-1456: census
		# attempts permuted five same-label shapes); sorting BEFORE the
		# suffix pass keeps the file canonical for equal multisets.
		if ! awk -F '\t' '
			/^divergence-fingerprint\t/ {
				saw = 1
				if (NF != 3 || $2 == "" || length($3) != 64 || $3 !~ /^[0-9a-f]+$/) {
					bad = 1
					next
				}
				print $2 "\t" $3
			}
			END { if (!saw || bad) exit 1 }
		' "$input" >"$raw.unsorted"; then
			return 1
		fi
		sort -- "$raw.unsorted" >"$raw" || return 1
		awk -F '\t' -v OFS='\t' '{ if (++seen[$1] > 1) $1 = $1 "-" seen[$1]; print }' "$raw" >"$output"
		return $?
	}

	pins_match() {
		local fingerprints=$1
		local expected="$fingerprint_dir/pins"
		local raw="$expected.raw"
		if [[ -z "$pins_file" || ! -f "$pins_file" ]]; then
			return 1
		fi
		if ! awk -F '\t' -v s="$scenario" '
			NR == 1 { next }
			$1 == s {
				found = 1
				if (NF != 4 || $2 == "" || length($3) != 64 || $3 !~ /^[0-9a-f]+$/) {
					bad = 1
					next
				}
				print $2 "\t" $3
			}
			END { if (!found || bad) exit 1 }
		' "$pins_file" >"$raw.unsorted"; then
			return 1
		fi
		# Same canonical repeat-suffix as extract_fingerprints: sort first, so
		# the Nth row of a label is deterministic and permuted repeats of one
		# probe line compare as the multiset they are (DP-1456).
		sort -- "$raw.unsorted" >"$raw" || return 1
		awk -F '\t' -v OFS='\t' '{ if (++seen[$1] > 1) $1 = $1 "-" seen[$1]; print }' "$raw" >"$expected" || return 1
		diff -- "$expected" "$fingerprints" >/dev/null
	}

	classify_content_pair() {
		local first=${content_attempts[0]}
		local second=${content_attempts[1]}
		local first_fingerprints="$fingerprint_dir/attempt$first"
		local second_fingerprints="$fingerprint_dir/attempt$second"
		if ! diff -- "$first_fingerprints" "$second_fingerprints" >/dev/null; then
			if [[ $in_baseline -eq 1 && $declared_unstable -eq 1 ]]; then
				write_result EXPECTED_UNSTABLE
				printf 'EXPECTED_UNSTABLE %s (ledger-backed divergence declared run-varying in the manifest)\n' "$scenario"
				return
			fi
			if [[ $in_baseline -eq 1 ]]; then
				write_result UNPINNABLE
				printf 'UNPINNABLE %s (ledger-backed divergence; shape unpinnable — run-varying bytes; requires human clearance)\n' "$scenario"
			else
				write_result INFRA 3
				printf 'INFRA %s (unstable divergence across content attempts; not classified as content)\n' "$scenario" >&2
			fi
			return
		fi
		if [[ $in_baseline -eq 1 ]]; then
			# A run-varying declaration means the shape is not pinnable at all;
			# two attempts agreeing by chance must not fall through to the pin
			# check, which has no pins for it and would mislabel it FAIL
			# (DP-1456 follow-up).
			if [[ $declared_unstable -eq 1 ]]; then
				write_result EXPECTED_UNSTABLE
				printf 'EXPECTED_UNSTABLE %s (ledger-backed divergence declared run-varying; attempts agreed this run)\n' "$scenario"
				return
			fi
			if pins_match "$second_fingerprints"; then
				write_result EXPECTED
				printf 'EXPECTED %s (ledger-backed divergence, pinned shape)\n' "$scenario"
			else
				write_result FAIL 3
				printf 'FAIL %s (divergence shape differs from pinned baseline)\n' "$scenario"
			fi
		else
			write_result FAIL 3
			printf 'FAIL %s (content divergence with no ledger row)\n' "$scenario"
		fi
	}

	while ((attempt < max_attempts)); do
		run_attempt
		if [[ $attempt_status -eq 0 ]]; then
			write_success
			return 0
		fi
		if is_timeout "$attempt_status"; then
			write_result TIMEOUT "$attempt_status"
			printf 'TIMEOUT %s (exit %d; not classified as a content diff)\n' "$scenario" "$attempt_status" >&2
			return 0
		fi
		if [[ $attempt_status -eq 5 ]]; then
			# DP-1427: transcripts matched but the RNG draw streams diverged. Draw
			# logs are deterministic, so one more attempt must reproduce it: a
			# second exit 5 is DRAW, anything else is a flaky run (INFRA).
			draw_attempts=$((draw_attempts + 1))
			if ((draw_attempts == 2)); then
				write_result DRAW 5
				# Name the scenario and seed: parallel workers interleave in the
				# census log, so an anonymous line can't be joined to its row.
				awk -v s="$scenario" -v seed="${seed:-1}" 'BEGIN { FS = OFS = "\t" }
					/^draw-parity/ { $2 = $2 OFS "scenario=" s OFS "seed=" seed; print; exit }' "$attempt_log" >&2 || true
				return 0
			fi
			if ((attempt == max_attempts)); then
				write_result INFRA 5
				printf 'INFRA %s (draw divergence lacked a confirming attempt within the %d-attempt budget)\n' "$scenario" "$max_attempts" >&2
				return 0
			fi
			continue
		fi
		if [[ $attempt_status -eq 3 ]]; then
			fingerprint_file="$fingerprint_dir/attempt$attempt"
			if ! extract_fingerprints "$attempt_log" "$fingerprint_file"; then
				write_result FAIL 3
				printf 'FAIL %s (missing or malformed divergence fingerprints)\n' "$scenario" >&2
				return 0
			fi
			content_attempts+=("$attempt")
			if ((${#content_attempts[@]} == 2)); then
				classify_content_pair
				return 0
			fi
			if ((attempt == max_attempts)); then
				write_result INFRA 3
				printf 'INFRA %s (content divergence lacked a confirming attempt within the %d-attempt budget)\n' "$scenario" "$max_attempts" >&2
				return 0
			fi
			continue
		fi
		if has_infra_signature "$attempt_log"; then
			if ((attempt == max_attempts)); then
				write_result INFRA "$attempt_status"
				printf 'INFRA %s (exit %d after the %d-attempt budget; not classified as a content diff)\n' "$scenario" "$attempt_status" "$max_attempts" >&2
				return 0
			fi
			printf 'RETRY %s (infrastructure-shaped attempt %d of %d)\n' "$scenario" "$attempt" "$max_attempts" >&2
			continue
		fi
		write_result FAIL "$attempt_status"
		printf 'FAIL %s (exit %d)\n' "$scenario" "$attempt_status" >&2
		sed -n '1,120p' "$attempt_log" >&2
		return 0
	done
}

main "$1"
