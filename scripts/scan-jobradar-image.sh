#!/usr/bin/env bash
# Checks that the jobradar demo image holds no personal data.
#
#   bash scripts/scan-jobradar-image.sh [image] [real-cv.tex]
#
# 1. Files: the image must be the distroless base plus exactly /jobradar and
#    /labcheck (no .db, .pdf, .tex, config or notes files).
# 2. Binaries: no local paths, no .claude directories, no e-mail address
#    other than example.com ones.
# 3. If the real CV is given (default ../jobradar/data/cv.tex), its name,
#    e-mail addresses and first bullets must not appear anywhere in the
#    image. They are read from the CV and never printed.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${1:-showcase-jobradar}
real_cv=${2:-../jobradar/data/cv.tex}
base=gcr.io/distroless/static-debian12:nonroot

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export_fs() { # image dir
	local id
	# The base image has no command; the container is never started.
	id=$(docker create "$1" unused)
	mkdir -p "$2"
	docker export "$id" | tar -x -C "$2" 2>/dev/null || true
	docker rm "$id" >/dev/null
}
fail=0
bad() { echo "FAIL: $*"; fail=1; }

docker pull -q "$base" >/dev/null 2>&1 || true
export_fs "$image" "$work/img"
export_fs "$base" "$work/base"
(cd "$work/img" && find . \( -type f -o -type l \) | sort) >"$work/img.list"
(cd "$work/base" && find . \( -type f -o -type l \) | sort) >"$work/base.list"
extra=$(comm -23 "$work/img.list" "$work/base.list" | grep -v '^\./\.dockerenv$' || true)
if [ "$extra" != "$(printf './jobradar\n./labcheck')" ]; then
	bad "files beyond the distroless base: $(echo "$extra" | tr '\n' ' ')"
else
	echo "ok: only /jobradar and /labcheck on top of $base"
fi
risky=$(grep -iE '\.(db|sqlite|pdf|tex|ya?ml|env)$|cv|profile|notes|\.claude' "$work/img.list" | grep -v '^\./usr/share/' || true)
[ -z "$risky" ] && echo "ok: no database, PDF, LaTeX, config or notes files" || bad "suspicious files: $risky"

bins=("$work/img/jobradar" "$work/img/labcheck")
for pat in '[A-Za-z]:[\\/](Users|Personal|Temp|Tectonic)' '/mnt/[a-z]/' '/home/[a-z]' '\.claude' 'AppData'; do
	if grep -aqE "$pat" "${bins[@]}"; then bad "binary matches $pat"; fi
done
emails=$(grep -aoE '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}' "${bins[@]}" | cut -d: -f2- |
	grep -vE '@example\.com$' | sort -u || true)
# Go's standard library carries a few addresses in test vectors and docs;
# anything else is a finding.
emails=$(echo "$emails" | grep -vE '@(golang\.org|google\.com|example\.(org|net)|x\.com|y\.com)$' | grep -v '^$' || true)
[ -z "$emails" ] && echo "ok: no e-mail address except example.com" || bad "e-mail addresses in binaries: $(echo "$emails" | wc -l)"
echo "info: image size $(docker image inspect -f '{{.Size}}' "$image" | awk '{printf "%.1f MB", $1/1e6}')"

if [ -f "$real_cv" ]; then
	needles=()
	name=$(grep -oP '\\Huge\s*(\\scshape\s*)?\K[^}\\]+' "$real_cv" | head -1 | sed 's/[[:space:]]*$//' || true)
	[ -n "$name" ] && needles+=("$name")
	while IFS= read -r e; do needles+=("$e"); done < <(grep -oE '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[a-z]{2,}' "$real_cv" | sort -u)
	while IFS= read -r b; do needles+=("$b"); done < <(grep -oP '\\resumeItem\{\K[^}\\]{30,}' "$real_cv" | cut -c1-40 | head -5)
	found=0
	for n in "${needles[@]}"; do
		if grep -raqF -- "$n" "$work/img"; then found=$((found + 1)); fi
	done
	if [ "$found" -eq 0 ]; then
		echo "ok: none of ${#needles[@]} markers from the real CV (name, e-mail, bullets) is in the image"
	else
		bad "$found of ${#needles[@]} markers from the real CV found in the image"
	fi
else
	echo "skip: no real CV at $real_cv"
fi

[ "$fail" -eq 0 ] && echo "PASS: jobradar image scan" || { echo "FAIL: jobradar image scan"; exit 1; }
