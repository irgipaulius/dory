#!/bin/sh
# Engine installer and toolchain check for Dory.
#
# --check only looks for a compiler, cmake, OpenBLAS and the Python modules
# numpy + pybind11. It must finish in seconds: it does not download models
# and it does not compile CTranslate2. CoGS runs it with a 2 minute cap.
#
# --install builds CTranslate2 from a pinned tag into $DORY_ENGINE_DIR and
# converts the pinned Opus-MT zips to int8. Safe to re-run.

set -u

ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
ENGINE="${DORY_ENGINE_DIR:-$ROOT/data/engine}"
CT2_TAG="${DORY_CT2_TAG:-v4.9.1}"
CT2_URL="${DORY_CT2_URL:-https://github.com/OpenNMT/CTranslate2.git}"
JOBS="${DORY_BUILD_JOBS:-1}"
CATALOG="$SCRIPT_DIR/models.tsv"

usage() {
	cat <<'EOF'
usage: engine.sh --check | --install | --help

  --check    verify cmake, a C++17 compiler, OpenBLAS, numpy and pybind11
  --install  build CTranslate2 (if needed) and download enabled Opus-MT models
EOF
}

have() {
	command -v "$1" >/dev/null 2>&1
}

cxx_ok() {
	if have c++; then
		return 0
	fi
	if have clang++; then
		return 0
	fi
	if have g++; then
		return 0
	fi
	return 1
}

pkgconfig_bin() {
	if have pkg-config; then
		echo pkg-config
		return 0
	fi
	if have pkgconf; then
		echo pkgconf
		return 0
	fi
	return 1
}

openblas_ok() {
	pc=$(pkgconfig_bin) || return 1
	if "$pc" --exists openblas; then
		return 0
	fi
	if "$pc" --exists openblas64; then
		return 0
	fi
	return 1
}

py_ok() {
	sh "$SCRIPT_DIR/python.sh" -c "import numpy, pybind11" >/dev/null 2>&1
}

do_check() {
	missing=0
	if ! have cmake; then
		echo "engine check: cmake not found" >&2
		missing=1
	fi
	if ! cxx_ok; then
		echo "engine check: C++ compiler not found (c++, clang++ or g++)" >&2
		missing=1
	fi
	if ! pkgconfig_bin >/dev/null; then
		echo "engine check: pkg-config not found" >&2
		missing=1
	elif ! openblas_ok; then
		echo "engine check: OpenBLAS not found (pkg-config openblas)" >&2
		missing=1
	fi
	if ! py_ok; then
		echo "engine check: python cannot import numpy and pybind11" >&2
		missing=1
	fi
	return "$missing"
}

ct2_lib_present() {
	for lib in \
		"$ENGINE/ct2/lib/libctranslate2.so" \
		"$ENGINE/ct2/lib64/libctranslate2.so" \
		"$ENGINE/ct2/lib/libctranslate2.dylib" \
		"$ENGINE/ct2/lib/libctranslate2.so.4"
	do
		if [ -f "$lib" ]; then
			return 0
		fi
	done
	# Versioned sonames (libctranslate2.so.4.9.1).
	for dir in "$ENGINE/ct2/lib" "$ENGINE/ct2/lib64"; do
		if [ -d "$dir" ] && ls "$dir"/libctranslate2.so* >/dev/null 2>&1; then
			return 0
		fi
	done
	return 1
}

build_ct2() {
	if ct2_lib_present && [ -x "$ENGINE/venv/bin/python" ]; then
		if DORY_ENGINE_DIR="$ENGINE" sh "$SCRIPT_DIR/python.sh" -c "import ctranslate2" >/dev/null 2>&1; then
			echo "engine: CTranslate2 already built"
			return 0
		fi
	fi
	mkdir -p "$ENGINE/src" "$ENGINE/ct2"
	src="$ENGINE/src/CTranslate2"
	if [ ! -d "$src/.git" ]; then
		rm -rf "$src"
		git clone --depth 1 --branch "$CT2_TAG" "$CT2_URL" "$src"
	fi
	# setup.py only passes -fPIC and an rpath on Linux. FreeBSD needs both.
	if [ "$(uname -s)" = "FreeBSD" ]; then
		python3 - "$src/python/setup.py" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
text = p.read_text()
old = 'elif sys.platform == "linux":'
new = 'elif sys.platform == "linux" or sys.platform.startswith("freebsd"):'
if 'startswith("freebsd")' not in text:
    if old not in text:
        raise SystemExit("setup.py has no linux branch to patch")
    p.write_text(text.replace(old, new, 1))
PY
	fi
	build="$src/build"
	cmake -S "$src" -B "$build" \
		-DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX="$ENGINE/ct2" \
		-DWITH_MKL=OFF \
		-DWITH_OPENBLAS=ON \
		-DOPENMP_RUNTIME=COMP \
		-DWITH_CUDA=OFF \
		-DWITH_CUDNN=OFF \
		-DWITH_DNNL=OFF \
		-DBUILD_CLI=OFF
	cmake --build "$build" -j "$JOBS"
	cmake --install "$build"
	py=$(command -v python3 || command -v python3.11 || true)
	if [ -n "${COGS_PYTHON:-}" ]; then
		py="$COGS_PYTHON"
	fi
	if [ -z "$py" ]; then
		echo "engine: no python to create the venv" >&2
		return 1
	fi
	if [ ! -x "$ENGINE/venv/bin/python" ]; then
		"$py" -m venv --system-site-packages "$ENGINE/venv"
	fi
	# Bindings are built from the pinned source. Do not pip install ctranslate2.
	# --no-deps keeps PyPI from replacing the OS numpy package.
	(
		cd "$src/python" || exit 1
		CTRANSLATE2_ROOT="$ENGINE/ct2" \
			LD_LIBRARY_PATH="$ENGINE/ct2/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" \
			LIBRARY_PATH="$ENGINE/ct2/lib${LIBRARY_PATH:+:$LIBRARY_PATH}" \
			CMAKE_BUILD_PARALLEL_LEVEL="$JOBS" \
			"$ENGINE/venv/bin/pip" install --no-deps --no-build-isolation .
	)
	"$ENGINE/venv/bin/pip" install sentencepiece
	DORY_USE_VENV=1 DORY_ENGINE_DIR="$ENGINE" sh "$SCRIPT_DIR/python.sh" -c "import ctranslate2, sentencepiece"
}

pair_version() {
	src=$1
	tgt=$2
	tag=$3
	printf 'opus-mt-%s-%s@%s-int8' "$src" "$tgt" "$tag"
}

install_pair() {
	src=$1
	tgt=$2
	url=$3
	tag=$4
	name="${src}-${tgt}"
	out="$ENGINE/models/$name"
	ver=$(pair_version "$src" "$tgt" "$tag")
	if [ -f "$out/model.bin" ] && [ -f "$out/VERSION" ]; then
		echo "engine: model $name ready"
		return 0
	fi
	mkdir -p "$ENGINE/downloads" "$ENGINE/src/models" "$out"
	zip="$ENGINE/downloads/${name}-${tag}.zip"
	part="$zip.part"
	if [ ! -f "$zip" ]; then
		echo "engine: downloading $url"
		curl -fL --retry 3 --retry-delay 2 -C - -o "$part" "$url"
		mv "$part" "$zip"
	fi
	unpack="$ENGINE/src/models/$name"
	rm -rf "$unpack"
	mkdir -p "$unpack"
	if ! tar -xf "$zip" -C "$unpack"; then
		unzip -q -o "$zip" -d "$unpack"
	fi
	model_dir=$(find "$unpack" -name decoder.yml -print | head -n 1)
	if [ -z "$model_dir" ]; then
		echo "engine: $name zip has no decoder.yml" >&2
		return 1
	fi
	model_dir=$(dirname "$model_dir")
	rm -rf "$out"
	DORY_ENGINE_DIR="$ENGINE" sh "$SCRIPT_DIR/python.sh" -m ctranslate2.converters.opus_mt \
		--model_dir "$model_dir" --output_dir "$out" --quantization int8
	find "$model_dir" -name '*.spm' -exec cp {} "$out/" \;
	printf '%s\n' "$ver" > "$out/VERSION"
	echo "engine: installed $ver"
}

install_models() {
	list="$ENGINE/enabled.list"
	if [ ! -f "$list" ]; then
		echo "engine: no enabled.list, skipping model download"
		return 0
	fi
	while IFS='	' read -r src tgt; do
		[ -n "${src:-}" ] || continue
		case "$src" in \#*) continue ;; esac
		found=0
		while IFS='	' read -r csrc ctgt url tag; do
			[ -n "${csrc:-}" ] || continue
			case "$csrc" in \#*) continue ;; esac
			if [ "$csrc" = "$src" ] && [ "$ctgt" = "$tgt" ]; then
				found=1
				install_pair "$src" "$tgt" "$url" "$tag" || echo "engine: $src-$tgt failed" >&2
				break
			fi
		done < "$CATALOG"
		if [ "$found" -eq 0 ]; then
			echo "engine: no pinned model for $src-$tgt" >&2
		fi
	done < "$list"
}

do_install() {
	export DORY_ENGINE_DIR="$ENGINE"
	mkdir -p "$ENGINE"
	build_ct2
	install_models
}

cmd=${1:-}
case "$cmd" in
--help | -h)
	usage
	exit 0
	;;
--check)
	do_check
	;;
--install)
	set -e
	do_install
	;;
*)
	usage >&2
	exit 2
	;;
esac
