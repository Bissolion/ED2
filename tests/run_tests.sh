#!/usr/bin/env bash
# Roda todos os testes: workload público, workloads grandes do grupo e unittest.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

run_pair() {  # $1 = diretório dos workloads, $2 = fase 1, $3 = fase 2
  local data="$TMP/data-$2"
  for name in "$2" "$3"; do
    local start end
    start=$(date +%s.%N)
    ./run.sh --data-dir "$data" --input "$1/$name.jsonl" --output "$TMP/$name.out.jsonl"
    end=$(date +%s.%N)
    printf '%-24s ' "$name:"
    python3 scripts/check_results.py "$1/$name.expected.jsonl" "$TMP/$name.out.jsonl"
    printf '%-24s %.2fs, %d operações\n' "" "$(awk "BEGIN{print $end - $start}")" "$(wc -l < "$1/$name.jsonl")"
  done
  echo "  arquivos em disco: $(du -sh "$data" | cut -f1)"
}

echo "== Workload público"
run_pair workloads/public persistence-setup persistence-restart

echo "== Workloads grandes do grupo"
python3 tests/gen_workloads.py "$TMP/large" > /dev/null
run_pair "$TMP/large" large-setup large-restart

echo "== Testes unitários"
python3 -m unittest discover -s tests -v
