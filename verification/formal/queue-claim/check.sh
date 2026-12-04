#!/bin/sh
# Run the queue-claim model through TLC.
#
# One command, one exit code: 0 the model holds, 1 the checker found a violation
# or could not run. TLC's own output goes to stdout, so a failure prints the
# counterexample in the state sequence that broke it.
#
# Usage: verification/formal/queue-claim/check.sh [--config FILE] [--spec FILE]
#
# The TLA+ tools are a single jar and a JDK 11+ runtime. This script finds them in
# this order and refuses to guess past it:
#   1. $TLA2TOOLS_JAR
#   2. verification/formal/.tools/tla2tools.jar (what install.sh writes)
#   3. tla2tools.jar on $PATH
# A missing jar is an environment answer (exit 3), not a product finding.
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
spec="$here/QueueClaim.tla"
config="$here/QueueClaim.cfg"

while [ $# -gt 0 ]; do
	case "$1" in
	--config) config=$2; shift 2 ;;
	--spec) spec=$2; shift 2 ;;
	*) echo "check.sh: unknown argument $1" >&2; exit 2 ;;
	esac
done

jar=""
for candidate in "${TLA2TOOLS_JAR:-}" "$here/../.tools/tla2tools.jar" "$(command -v tla2tools.jar 2>/dev/null || true)"; do
	if [ -n "$candidate" ] && [ -f "$candidate" ]; then jar=$candidate; break; fi
done
if [ -z "$jar" ]; then
	echo "check.sh: no tla2tools.jar found; run install.sh or set TLA2TOOLS_JAR" >&2
	exit 3
fi
if ! command -v java >/dev/null 2>&1; then
	echo "check.sh: no java on PATH; TLC needs a JDK 11 or newer" >&2
	exit 3
fi

# -deadlock: a quiescent state where every item is done or the claimers idle is
# the model's terminal point, not a found bug, so deadlock checking is off.
# TLC answers 12 when the model holds and 11 when an invariant is violated; the
# toy maps only the first to success so a violated invariant stays a failure.
# TLC answers 12 when the model holds and 11 when an invariant is violated, and
# some releases answer 0 on success. The status alone is not enough: a violated
# invariant must never read as a pass, so the output is checked too.
set +e
output=$(java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -cleanup -deadlock -config "$config" "$spec" 2>&1)
status=$?
set -e
printf '%s\n' "$output"
if printf '%s' "$output" | grep -q 'Invariant .* is violated'; then exit 1; fi
if [ "$status" -eq 0 ] || [ "$status" -eq 12 ]; then exit 0; fi
exit 1
