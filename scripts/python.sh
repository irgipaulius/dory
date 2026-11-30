#!/bin/sh
# Pick an interpreter. A `-c` invocation is the toolchain check and uses the
# system Python (or COGS_PYTHON), unless DORY_USE_VENV=1. Running a script
# prefers the engine venv so the worker sees the locally built ctranslate2.
if [ "${1:-}" != "-c" ] || [ "${DORY_USE_VENV:-}" = "1" ]; then
	engine="${DORY_ENGINE_DIR:-}"
	if [ -z "$engine" ]; then
		root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
		engine="$root/data/engine"
	fi
	venv_py="$engine/venv/bin/python"
	if [ -x "$venv_py" ]; then
		prefix="$engine/ct2"
		libdir="$prefix/lib"
		if [ -d "$prefix/lib64" ]; then
			libdir="$prefix/lib64:$libdir"
		fi
		# FreeBSD rtld and the Linux dynamic linker both honor LD_LIBRARY_PATH.
		export CTRANSLATE2_ROOT="$prefix"
		export LD_LIBRARY_PATH="$libdir${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
		export LIBRARY_PATH="$libdir${LIBRARY_PATH:+:$LIBRARY_PATH}"
		export DYLD_LIBRARY_PATH="$libdir${DYLD_LIBRARY_PATH:+:$DYLD_LIBRARY_PATH}"
		exec "$venv_py" "$@"
	fi
fi
if [ -n "${COGS_PYTHON:-}" ]; then
	exec "$COGS_PYTHON" "$@"
fi
for p in python3 python3.13 python3.12 python3.11 python3.10; do
	if command -v "$p" >/dev/null 2>&1; then
		exec "$p" "$@"
	fi
done
echo "python.sh: no python3 on PATH (install it or set COGS_PYTHON)" >&2
exit 127
