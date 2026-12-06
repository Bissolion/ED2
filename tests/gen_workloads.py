"""Gera workloads grandes + respostas esperadas usando um dict como modelo.

Uso: python3 tests/gen_workloads.py [DIR_SAIDA]

Gera dois workloads executados em sequência no mesmo diretório de dados:
    large-setup.jsonl   / large-setup.expected.jsonl
    large-restart.jsonl / large-restart.expected.jsonl
O modelo (dict) existe só no gerador de testes, não no engine.
"""

import json
import random
import sys
from pathlib import Path

SEED = 2026
N_KEYS = 5000


def value_for(rng, key, version):
    size = rng.choice([0, 1, 10, 100, 1000, 5000])
    base = "k%d-v%d-çãé-" % (key, version)
    return (base * (size // len(base) + 1))[:size] if size else ""


def gen_phase(rng, model, n_ops, start_id, keys):
    ops, exp = [], []
    op_id = start_id
    for _ in range(n_ops):
        op_id += 1
        key = rng.choice(keys)
        r = rng.random()
        if r < 0.45:
            v = value_for(rng, key, op_id)
            model[key] = v
            ops.append({"id": op_id, "op": "put", "key": key, "value": v})
            exp.append({"id": op_id, "status": "ok"})
        elif r < 0.80:
            ops.append({"id": op_id, "op": "get", "key": key})
            if key in model:
                exp.append({"id": op_id, "status": "ok", "value": model[key]})
            else:
                exp.append({"id": op_id, "status": "not_found"})
        else:
            ops.append({"id": op_id, "op": "delete", "key": key})
            exp.append({"id": op_id, "status": "ok" if key in model else "not_found"})
            model.pop(key, None)
    op_id += 1
    ops.append({"id": op_id, "op": "verify"})
    exp.append({"id": op_id, "status": "ok"})
    return ops, exp, op_id


def write(path, rows):
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        for row in rows:
            f.write(json.dumps(row, ensure_ascii=False) + "\n")


def main():
    out = Path(sys.argv[1] if len(sys.argv) > 1 else Path(__file__).parent / "workloads")
    out.mkdir(parents=True, exist_ok=True)
    rng = random.Random(SEED)
    keys = [rng.randrange(0, 2 ** 64) for _ in range(N_KEYS)] + [0, 2 ** 64 - 1]
    model = {}

    # Fase 1: insere todas as chaves uma vez e depois faz operações aleatórias.
    ops, exp = [], []
    op_id = 0
    for k in keys:
        op_id += 1
        v = value_for(rng, k, op_id)
        model[k] = v
        ops.append({"id": op_id, "op": "put", "key": k, "value": v})
        exp.append({"id": op_id, "status": "ok"})
    more_ops, more_exp, op_id = gen_phase(rng, model, 15000, op_id, keys)
    write(out / "large-setup.jsonl", ops + more_ops)
    write(out / "large-setup.expected.jsonl", exp + more_exp)

    # Fase 2 (novo processo): confere tudo e continua operando.
    ops, exp = [], []
    for k in keys:
        op_id += 1
        ops.append({"id": op_id, "op": "get", "key": k})
        if k in model:
            exp.append({"id": op_id, "status": "ok", "value": model[k]})
        else:
            exp.append({"id": op_id, "status": "not_found"})
    more_ops, more_exp, op_id = gen_phase(rng, model, 15000, op_id, keys)
    write(out / "large-restart.jsonl", ops + more_ops)
    write(out / "large-restart.expected.jsonl", exp + more_exp)
    print("workloads gerados em %s" % out)


if __name__ == "__main__":
    main()
