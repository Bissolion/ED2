#!/usr/bin/env bash
# Gera o zip de entrega a partir do último commit e testa o zip extraído.
# Uso: tests/make_zip.sh SIGLA_DO_GRUPO   (ex.: MLG)
set -euo pipefail
[ $# -eq 1 ] || { echo "uso: $0 SIGLA_DO_GRUPO" >&2; exit 2; }
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
ZIP="$ROOT/ED2_2026_2_grupo-$1.zip"
[ -f report.pdf ] || { echo "erro: report.pdf não encontrado na raiz" >&2; exit 1; }

rm -f "$ZIP"
git archive --format=zip -o "$ZIP" HEAD

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
python3 -c 'import sys, zipfile; zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])' "$ZIP" "$TMP/x"
cd "$TMP/x"
for f in README.md run.sh report.pdf src tests; do
  [ -e "$f" ] || { echo "erro: $f faltando na raiz do zip" >&2; exit 1; }
done
chmod +x run.sh
for n in persistence-setup persistence-restart; do
  ./run.sh --data-dir "$TMP/data" --input "workloads/public/$n.jsonl" --output "$TMP/$n.out"
  python3 scripts/check_results.py "workloads/public/$n.expected.jsonl" "$TMP/$n.out"
done
echo "zip pronto: $ZIP"
