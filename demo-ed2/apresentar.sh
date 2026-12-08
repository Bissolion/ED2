#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
d=demo-ed2
n=${1:-}
case "$n" in
  01|02|03|04|05|06) base="$d/base-aula" ;;
  07|08)
    base=$(mktemp -d)
    trap 'rm -rf "$base"' EXIT
    modelo=corrompida
    if [ "$n" = 08 ]; then modelo=sem-indice; fi
    cp "$d/$modelo/"* "$base/"
    echo "Arquivos antes da execução:"
    ls "$base"
    ;;
  09|10)
    base=$(mktemp -d)
    trap 'rm -rf "$base"' EXIT
    ;;
  *) echo "Uso: bash demo-ed2/apresentar.sh 01 (até 10)" >&2; exit 2 ;;
esac
rodar() {
  ./run.sh --data-dir "$base" --input "$d/$1.jsonl" --output "$d/resultado-$1.jsonl"
}
case "$n" in
  09)
    (ulimit -v 32768 && rodar 09)
    echo "Gravações com status ok:"
    grep -c '"status":"ok"' "$d/resultado-09.jsonl"
    ls -lh "$base/data.log"
    (ulimit -v 32768 && rodar 09-consulta)
    python3 - "$d/resultado-09-consulta.jsonl" <<'PY'
import json, sys
with open(sys.argv[1]) as f:
    get, verify = map(json.loads, f)
print("GET:", get["status"], get["value"][:14], "...")
print("VERIFY:", verify["status"])
PY
    ;;
  10)
    if (ulimit -v 32768 && rodar 10); then
      echo "O pedido terminou sem o erro esperado."; exit 1
    else
      echo "Código de saída do pedido grande: $?"
    fi
    rodar 02
    cat "$d/resultado-02.jsonl"
    ;;
  *)
    rodar "$n"
    cat "$d/resultado-$n.jsonl"
    if [ "$n" = 08 ]; then echo "Arquivos após reabrir:"; ls "$base"; fi
    ;;
esac
