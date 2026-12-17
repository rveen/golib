#!/usr/bin/env bash
#
# mvpdfs.sh - move every PDF found under a directory to a destination
# directory, naming each one after its MD5 sum ($MD5.pdf). Files with the
# same content get the same name, so duplicates collapse into one.
# Each move is logged in DEST/index.txt as a line "original-path<TAB>new-name".
#
# Usage: mvpdfs.sh [-n|--dry-run] [-d DEST] DIR
#
#   -n, --dry-run   show what would be moved, change nothing
#   -d DEST         destination directory (default: /files/pdfs)
#   -h, --help      show this help

set -euo pipefail

DEST=/files/pdfs
DRYRUN=0

usage() {
    sed -n '2,/^$/s/^# \{0,1\}//p' "$0"
    exit "${1:-0}"
}

while [ $# -gt 0 ]; do
    case "$1" in
        -n|--dry-run) DRYRUN=1; shift ;;
        -d) [ $# -ge 2 ] || usage 1; DEST=$2; shift 2 ;;
        -h|--help) usage 0 ;;
        --) shift; break ;;
        -*) echo "unknown option: $1" >&2; usage 1 ;;
        *) break ;;
    esac
done

[ $# -eq 1 ] || usage 1
SRC=$1
[ -d "$SRC" ] || { echo "not a directory: $SRC" >&2; exit 1; }
SRC=$(realpath "$SRC")

if [ ! -d "$DEST" ]; then
    if [ "$DRYRUN" -eq 1 ]; then
        echo "would create directory $DEST"
    else
        mkdir -p "$DEST"
    fi
fi

# Absolute path of DEST, so it can be excluded from the search when it lies
# inside SRC.
DEST_ABS=$(realpath -m "$DEST")
INDEX="$DEST/index.txt"

moved=0 dups=0 errors=0
declare -A seen=()   # MD5s handled in this run (needed for dry run)

while IFS= read -r -d '' f; do
    if ! sum=$(md5sum -- "$f" | cut -d' ' -f1); then
        echo "error: cannot read $f" >&2
        errors=$((errors + 1))
        continue
    fi
    target="$DEST/$sum.pdf"

    if [ -e "$target" ] || [ -n "${seen[$sum]:-}" ]; then
        # Same MD5 already there: this file is a duplicate.
        if [ "$DRYRUN" -eq 1 ]; then
            echo "duplicate: $f -> $target (would be removed)"
        else
            rm -f -- "$f"
            echo "duplicate: $f -> $target (removed)"
        fi
        dups=$((dups + 1))
    else
        if [ "$DRYRUN" -eq 1 ]; then
            echo "would move: $f -> $target"
        else
            mv -n -- "$f" "$target"
            printf '%s\t%s\n' "$f" "$sum.pdf" >> "$INDEX"
            echo "moved: $f -> $target"
        fi
        seen[$sum]=1
        moved=$((moved + 1))
    fi
done < <(find "$SRC" -path "$DEST_ABS" -prune -o -type f -iname '*.pdf' -print0)

echo "----"
if [ "$DRYRUN" -eq 1 ]; then
    echo "dry run: $moved to move, $dups duplicates, $errors errors"
else
    echo "$moved moved, $dups duplicates removed, $errors errors"
fi
