#!/usr/bin/env bash
# capture_help_1.5.24.sh — recapture the reference `agy --help` surface.
#
# One section per command, stdout and stderr separately.
#
# Both streams are captured because the reference prints this help on stderr
# and leaves stdout empty; recording only one stream would silently pin half
# the surface.
#
# A throwaway HOME keeps the mutating subcommands (`plugin install`,
# `install`) away from the real plugin directory. It does NOT change the
# output: a pristine HOME and a warm one print the same bytes. (An earlier
# reading of this surface blamed a cold HOME for `conversations list --help`
# falling back to the root help. That was wrong — the real cause was zsh not
# word-splitting a loop variable, so `agy "conversations list" --help` was one
# argv and the CLI saw an unknown subcommand. Pass each word separately.)
set -uo pipefail

BIN="${BIN:-$HOME/.local/bin/agy}"
OUT="${OUT:-internal/cli/testdata/help_reference_1.5.24.txt}"

SCRATCH="$(mktemp -d)"
trap 'rm -rf "$SCRATCH"' EXIT
export HOME="$SCRATCH/home"
mkdir -p "$HOME/.gemini/antigravity-cli/cache"

# label|argv — argv is split on spaces deliberately, one word per argument.
SURFACES=(
  "agy --help|--help"
  "agy agent --help|agent --help"
  "agy agents --help|agents --help"
  "agy changelog --help|changelog --help"
  "agy conversations --help|conversations --help"
  "agy conversations list --help|conversations list --help"
  "agy conversations clean --help|conversations clean --help"
  "agy conversations compact --help|conversations compact --help"
  "agy help --help|help --help"
  "agy install --help|install --help"
  "agy mcp --help|mcp --help"
  "agy mic-serve --help|mic-serve --help"
  "agy models --help|models --help"
  "agy plugin --help|plugin --help"
  "agy plugins --help|plugins --help"
  "agy remote-control --help|remote-control --help"
  "agy update --help|update --help"
  "agy usage --help|usage --help"
)

: > "$OUT"
for entry in "${SURFACES[@]}"; do
  label="${entry%%|*}"
  argv="${entry#*|}"

  # shellcheck disable=SC2086  # the split is the point: one word per argv
  timeout 30 "$BIN" $argv > "$SCRATCH/out" 2> "$SCRATCH/err"

  printf '===BEGIN %s stdout===\n' "$label" >> "$OUT"
  cat "$SCRATCH/out" >> "$OUT"
  printf '===END===\n' >> "$OUT"

  printf '===BEGIN %s stderr===\n' "$label" >> "$OUT"
  cat "$SCRATCH/err" >> "$OUT"
  printf '===END===\n' >> "$OUT"
done

echo "wrote $OUT ($(wc -c < "$OUT") B, $(grep -c '^===BEGIN' "$OUT") sections)"
