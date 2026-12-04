#!/bin/sh
# Fetch the TLA+ tools (a single jar) into verification/formal/.tools/.
#
# Java is the only prerequisite and it is not installed here: this script checks
# for it and stops with a clear message instead of downloading a JDK. On macOS a
# JDK 11 or newer comes from `brew install openjdk` or from any vendor build; the
# version this repository was checked against is recorded in the skill.
#
# Usage: verification/formal/queue-claim/install.sh
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
tools="$here/../.tools"
jar="$tools/tla2tools.jar"
version=${TLA2TOOLS_VERSION:-1.8.0}
url="https://github.com/tlaplus/tlaplus/releases/download/v${version}/tla2tools.jar"

if ! command -v java >/dev/null 2>&1; then
	echo "install.sh: no java on PATH." >&2
	echo "install.sh: TLC needs a JDK 11 or newer; install one, then run this again." >&2
	exit 3
fi

if [ -f "$jar" ]; then
	echo "install.sh: $jar already present"
	exit 0
fi

mkdir -p "$tools"
echo "install.sh: downloading tla2tools.jar v${version}"
if ! curl -fsSL --max-time 300 -o "$jar.tmp" "$url"; then
	rm -f "$jar.tmp"
	echo "install.sh: download failed; network access to github.com is required" >&2
	exit 3
fi
mv "$jar.tmp" "$jar"
echo "install.sh: wrote $jar"
