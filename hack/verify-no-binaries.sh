#!/usr/bin/env bash
# Guard against committing compiled binaries or large (>5 MiB) non-LFS blobs.
# Usage:
#   hack/verify-no-binaries.sh            # check staged changes (pre-commit mode)
#   hack/verify-no-binaries.sh --all       # check all tracked files in HEAD/worktree
#   hack/verify-no-binaries.sh --rev REF  # check tree at git revision REF (CI mode)
set -euo pipefail
ROOT="$(git -C "$(dirname "${BASH_SOURCE[0]}")" rev-parse --show-toplevel)"
cd "$ROOT"
MAX_BYTES=$((5 * 1024 * 1024))
mode="${1:-staged}"
rev="${2:-}"

list_files() {
  case "$mode" in
    staged) git diff --cached --name-only --diff-filter=ACMR ;;
    --all)  git ls-files ;;
    --rev)  git ls-tree -r --name-only "$rev" ;;
    *) echo "unknown mode: $mode" >&2; exit 2 ;;
  esac
}

blob_info() {
  local f="$1"
  case "$mode" in
    staged) git cat-file -s ":$f" 2>/dev/null || echo 0 ;;
    --all)  git cat-file -s "HEAD:$f" 2>/dev/null || { [ -f "$f" ] && wc -c < "$f" || echo 0; } ;;
    --rev)  git cat-file -s "$rev:$f" 2>/dev/null || echo 0 ;;
  esac
}

has_elf_magic() {
  local f="$1" hdr
  case "$mode" in
    staged) hdr="$(git show ":$f" 2>/dev/null | head -c 4 | od -An -tx1 | tr -d ' \n' || true)" ;;
    --all)  hdr="$( (git show "HEAD:$f" 2>/dev/null || cat "$f" 2>/dev/null) | head -c 4 | od -An -tx1 | tr -d ' \n' )" ;;
    --rev)  hdr="$(git show "$rev:$f" 2>/dev/null | head -c 4 | od -An -tx1 | tr -d ' \n' || true)" ;;
  esac
  [ "$hdr" = "7f454c46" ]
}

failed=0
while IFS= read -r f; do
  [ -z "$f" ] && continue
  case "$f" in
    bin/*)
      echo "ERROR: build output must not be tracked: $f (add to .gitignore; run 'git rm --cached $f')" >&2
      failed=1
      continue
      ;;
  esac
  size="$(blob_info "$f")"
  if [ "${size:-0}" -gt "$MAX_BYTES" ] && ! git check-attr filter -- "$f" | grep -q 'lfs'; then
    echo "ERROR: tracked file exceeds 5 MiB ($size bytes): $f" >&2
    failed=1
    continue
  fi
  if has_elf_magic "$f"; then
    echo "ERROR: ELF binary must not be tracked: $f" >&2
    failed=1
  fi
done < <(list_files | sort -u)

if [ "$failed" -ne 0 ]; then
  exit 1
fi
echo "OK: no tracked binaries / oversized blobs detected ($mode${rev:+ $rev})"
