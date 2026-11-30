#!/bin/sh
# Engine installer and toolchain check for Dory.
#
# --check only looks for c++, cmake, ninja, OpenBLAS and SentencePiece.
# It must finish in seconds: it does not clone, compile, or download models.
# CoGS runs it with a 2 minute cap.
#
# --install builds CTranslate2 v4.9.1 (commit 88e735a) into $DORY_ENGINE_DIR,
# compiles engine/dory_engine.cc, and downloads the pinned Opus-MT CTranslate2
# models. Safe to re-run. A finished prefix is not rebuilt.

set -u

ROOT=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
SCRIPT_DIR=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
ENGINE="${DORY_ENGINE_DIR:-$ROOT/data/engine}"
CT2_TAG="${DORY_CT2_TAG:-v4.9.1}"
CT2_COMMIT="${DORY_CT2_COMMIT:-88e735a}"
CT2_URL="${DORY_CT2_URL:-https://github.com/OpenNMT/CTranslate2.git}"
JOBS="${DORY_BUILD_JOBS:-2}"
CATALOG="$SCRIPT_DIR/models.tsv"
NICE_LEVEL="${DORY_BUILD_NICE:-10}"

usage() {
	cat <<'EOF'
usage: engine.sh --check | --install | --help

  --check    verify c++, cmake, ninja, OpenBLAS and SentencePiece
  --install  build CTranslate2 (if needed), compile dory-engine, download models
EOF
}

have() {
	command -v "$1" >/dev/null 2>&1
}

cxx_bin() {
	if have c++; then
		echo c++
		return 0
	fi
	if have clang++; then
		echo clang++
		return 0
	fi
	if have g++; then
		echo g++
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
	"$pc" --exists openblas || "$pc" --exists openblas64
}

sentencepiece_ok() {
	pc=$(pkgconfig_bin) || return 1
	"$pc" --exists sentencepiece
}

do_check() {
	missing=0
	if ! have cmake; then
		echo "engine check: cmake not found" >&2
		missing=1
	fi
	if ! have ninja; then
		echo "engine check: ninja not found" >&2
		missing=1
	fi
	if ! cxx_bin >/dev/null; then
		echo "engine check: C++ compiler not found (c++, clang++ or g++)" >&2
		missing=1
	fi
	if ! pkgconfig_bin >/dev/null; then
		echo "engine check: pkg-config not found" >&2
		missing=1
	else
		if ! openblas_ok; then
			echo "engine check: OpenBLAS not found (pkg-config openblas)" >&2
			missing=1
		fi
		if ! sentencepiece_ok; then
			echo "engine check: SentencePiece not found (pkg-config sentencepiece)" >&2
			# sentencepiece.pc Requires.private protobuf-lite; a missing
			# protobuf package makes --exists fail even when the library is installed.
			"$pc" --print-errors --exists sentencepiece >/dev/null 2>&1 || 				"$pc" --exists sentencepiece --print-errors 2>&1 | sed 's/^/engine check: /' >&2 || true
			missing=1
		fi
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
	for dir in "$ENGINE/ct2/lib" "$ENGINE/ct2/lib64"; do
		if [ -d "$dir" ] && ls "$dir"/libctranslate2.so* >/dev/null 2>&1; then
			return 0
		fi
	done
	return 1
}

stamp_ok() {
	stamp="$ENGINE/ct2/STAMP"
	if [ ! -f "$stamp" ]; then
		return 1
	fi
	got=$(tr -d '[:space:]' < "$stamp")
	want="${CT2_TAG}@${CT2_COMMIT}"
	[ "$got" = "$want" ]
}

build_ct2() {
	if ct2_lib_present && stamp_ok; then
		echo "engine: CTranslate2 ${CT2_TAG} already built"
		return 0
	fi
	mkdir -p "$ENGINE/src" "$ENGINE/ct2"
	src="$ENGINE/src/CTranslate2"
	if [ -d "$src/.git" ]; then
		rev=$(git -C "$src" rev-parse HEAD 2>/dev/null || true)
		case "$rev" in
		${CT2_COMMIT}*) ;;
		*)
			rm -rf "$src"
			;;
		esac
	fi
	if [ ! -d "$src/.git" ]; then
		rm -rf "$src"
		git clone --depth 1 --recurse-submodules --branch "$CT2_TAG" "$CT2_URL" "$src"
	fi
	rev=$(git -C "$src" rev-parse HEAD)
	case "$rev" in
	${CT2_COMMIT}*) ;;
	*)
		echo "engine: CTranslate2 $CT2_TAG is $rev, want $CT2_COMMIT" >&2
		return 1
		;;
	esac
	# A non-recursive clone leaves these empty; cmake then dies with
	# "does not contain a CMakeLists.txt file". Skip unused CUDA/test/CLI
	# submodules (cutlass, thrust, ruy, googletest, cxxopts).
	if ! git -C "$src" submodule update --init third_party/spdlog third_party/cpu_features; then
		echo "engine: failed to fetch CTranslate2 submodules (spdlog, cpu_features)" >&2
		return 1
	fi
	build="$src/build"
	rm -rf "$build"
	cmake -S "$src" -B "$build" -G Ninja \
		-DCMAKE_BUILD_TYPE=Release \
		-DCMAKE_INSTALL_PREFIX="$ENGINE/ct2" \
		-DWITH_MKL=OFF \
		-DWITH_OPENBLAS=ON \
		-DWITH_RUY=OFF \
		-DOPENMP_RUNTIME=COMP \
		-DBUILD_CLI=OFF \
		-DBUILD_TESTS=OFF \
		-DWITH_CUDA=OFF \
		-DENABLE_CPU_DISPATCH=ON
	if have nice; then
		nice -n "$NICE_LEVEL" ninja -C "$build" -j "$JOBS"
	else
		ninja -C "$build" -j "$JOBS"
	fi
	ninja -C "$build" install
	printf '%s\n' "${CT2_TAG}@${CT2_COMMIT}" > "$ENGINE/ct2/STAMP"
	echo "engine: installed CTranslate2 ${CT2_TAG}@${CT2_COMMIT}"
}

compile_worker() {
	src="$ROOT/engine/dory_engine.cc"
	out="$ENGINE/dory-engine"
	if [ ! -f "$src" ]; then
		echo "engine: missing $src" >&2
		return 1
	fi
	if [ -x "$out" ] && [ "$out" -nt "$src" ] && [ "$out" -nt "$ENGINE/ct2/STAMP" ]; then
		echo "engine: dory-engine is up to date"
		return 0
	fi
	cxx=$(cxx_bin) || {
		echo "engine: no C++ compiler" >&2
		return 1
	}
	pc=$(pkgconfig_bin) || {
		echo "engine: no pkg-config" >&2
		return 1
	}
	sp_cflags=$("$pc" --cflags sentencepiece)
	sp_libs=$("$pc" --libs sentencepiece)
	libdir="$ENGINE/ct2/lib"
	if [ -d "$ENGINE/ct2/lib64" ]; then
		libdir="$ENGINE/ct2/lib64:$libdir"
	fi
	# shellcheck disable=SC2086
	"$cxx" -std=c++17 -O2 -o "$out" "$src" \
		-I"$ENGINE/ct2/include" \
		$sp_cflags \
		-L"$ENGINE/ct2/lib" \
		-Wl,-rpath,"$ENGINE/ct2/lib" \
		-Wl,-rpath,/usr/local/lib \
		-lctranslate2 \
		$sp_libs \
		-pthread
	echo "engine: compiled $out"
}

download_file() {
	url=$1
	dest=$2
	part="$dest.part"
	if [ -f "$dest" ]; then
		return 0
	fi
	mkdir -p "$(dirname "$dest")"
	if have curl; then
		curl -fL --retry 3 --retry-delay 2 -o "$part" "$url"
	elif have fetch; then
		fetch -o "$part" "$url"
	else
		echo "engine: need curl or fetch to download models" >&2
		return 1
	fi
	mv "$part" "$dest"
}

layout_files() {
	case "$1" in
	ct2fast)
		echo "config.json model.bin shared_vocabulary.txt source.spm target.spm"
		;;
	spmjson)
		echo "config.json model.bin shared_vocabulary.json source.spm target.spm"
		;;
	argos)
		echo "config.json model.bin sentencepiece.model bpe.model shared_vocabulary.txt shared_vocabulary.json"
		;;
	*)
		return 1
		;;
	esac
}

pair_ready() {
	dir=$1
	if [ ! -f "$dir/model.bin" ]; then
		return 1
	fi
	if [ ! -f "$dir/source.spm" ] && [ ! -f "$dir/sentencepiece.model" ] && [ ! -f "$dir/bpe.model" ]; then
		return 1
	fi
	if [ ! -f "$dir/shared_vocabulary.txt" ] && [ ! -f "$dir/shared_vocabulary.json" ]; then
		return 1
	fi
	return 0
}

install_pair() {
	src=$1
	tgt=$2
	layout=$3
	repo=$4
	rev=$5
	name="${src}-${tgt}"
	out="$ENGINE/models/$name"
	ver="opus-mt-${src}-${tgt}@${rev}-float32"
	if [ -f "$out/model.bin" ] && [ -f "$out/VERSION" ] && pair_ready "$out"; then
		echo "engine: model $name ready"
		return 0
	fi
	mkdir -p "$out"
	files=$(layout_files "$layout") || {
		echo "engine: unknown layout $layout" >&2
		return 1
	}
	for file in $files; do
		url="https://huggingface.co/${repo}/resolve/${rev}/${file}"
		if ! download_file "$url" "$out/$file"; then
			rm -f "$out/$file" "$out/$file.part"
			case "$file" in
			model.bin)
				echo "engine: $name failed to download model.bin" >&2
				return 1
				;;
			esac
		fi
	done
	if ! pair_ready "$out"; then
		echo "engine: $name is missing model, sentencepiece, or vocabulary files" >&2
		return 1
	fi
	if [ ! -f "$out/config.json" ]; then
		printf '%s\n' '{"bos_token":"<s>","eos_token":"</s>","decoder_start_token":"</s>","unk_token":"<unk>"}' > "$out/config.json"
	fi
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
		case "$src" in
		\#*) continue ;;
		esac
		found=0
		while IFS='	' read -r csrc ctgt layout repo rev; do
			[ -n "${csrc:-}" ] || continue
			case "$csrc" in
			\#*) continue ;;
			esac
			if [ "$csrc" = "$src" ] && [ "$ctgt" = "$tgt" ]; then
				found=1
				install_pair "$src" "$tgt" "$layout" "$repo" "$rev" || echo "engine: $src-$tgt failed" >&2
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
	compile_worker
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
