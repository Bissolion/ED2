"""Ponto de entrada: lê operações JSONL e grava as respostas JSONL.

Uso:
    python3 src/main.py --data-dir DIR --input ENTRADA.jsonl --output SAIDA.jsonl
"""

import argparse
import json
import sys

from ase.engine import StorageEngine
from ase.errors import EngineError
from ase.protocol import error, handle


def parse_args(argv):
    p = argparse.ArgumentParser(description="Persistent storage engine (ED II)")
    p.add_argument("--data-dir", required=True, help="diretório dos arquivos persistentes")
    p.add_argument("--input", required=True, help="arquivo JSONL de operações")
    p.add_argument("--output", required=True, help="arquivo JSONL de respostas")
    return p.parse_args(argv)


def dump(obj):
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":"))


def main(argv=None):
    args = parse_args(argv)

    try:
        infile = open(args.input, "r", encoding="utf-8")
    except OSError as exc:
        print("erro: não foi possível abrir a entrada: %s" % exc, file=sys.stderr)
        return 2
    try:
        outfile = open(args.output, "w", encoding="utf-8", newline="\n")
    except OSError as exc:
        print("erro: não foi possível criar a saída: %s" % exc, file=sys.stderr)
        infile.close()
        return 2

    engine = None
    exit_code = 0
    try:
        engine = StorageEngine(args.data_dir)
    except (EngineError, OSError) as exc:
        # Não aborta em silêncio: avisa no stderr e responde erro a cada operação.
        print("erro: não foi possível abrir o diretório de dados: %s" % exc, file=sys.stderr)
        exit_code = 1

    try:
        with infile, outfile:
            for number, line in enumerate(infile, start=1):
                if not line.strip():
                    continue
                try:
                    req = json.loads(line)
                except json.JSONDecodeError as exc:
                    resp = error(None, "linha %d: JSON inválido (%s)" % (number, exc.msg))
                else:
                    if isinstance(req, dict):
                        resp = handle(engine, req)
                    else:
                        resp = error(None, "linha %d: esperado um objeto JSON" % number)
                outfile.write(dump(resp) + "\n")
    finally:
        if engine is not None:
            engine.close()
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
