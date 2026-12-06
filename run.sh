#!/usr/bin/env bash
# Contrato: ./run.sh --data-dir CAMINHO --input CAMINHO --output CAMINHO
set -euo pipefail
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec python3 "$DIR/src/main.py" "$@"
