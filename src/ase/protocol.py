"""Tradução entre linhas JSONL e chamadas ao engine."""

import json
import struct

from .errors import CorruptionError

UINT64_MAX = 2 ** 64 - 1


class RequestError(Exception):
    """Requisição malformada (campo ausente, tipo errado...)."""


def error(op_id, message):
    return {"id": op_id, "status": "error", "message": message}


def parse_key(req):
    if "key" not in req:
        raise RequestError("campo 'key' ausente")
    key = req["key"]
    if isinstance(key, bool) or not isinstance(key, int):
        raise RequestError("'key' deve ser um inteiro uint64")
    if key < 0 or key > UINT64_MAX:
        raise RequestError("'key' fora do intervalo de uint64 (0 a 2^64-1)")
    return key


def encode_value(value):
    # O valor é guardado como o texto JSON correspondente (UTF-8), então
    # strings e qualquer outro tipo JSON voltam exatamente como entraram.
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode("utf-8")


def decode_value(raw):
    return json.loads(raw.decode("utf-8"))


def handle(engine, req):
    """Executa uma requisição (dict) e devolve a resposta (dict)."""
    if "id" not in req:
        # O protocolo exige um id em toda operação; sem ele a operação não é
        # executada. A unicidade dos ids é responsabilidade do workload.
        return error(None, "campo 'id' ausente")
    op_id = req["id"]
    op = req.get("op")
    try:
        if not isinstance(op, str):
            raise RequestError("campo 'op' ausente ou inválido")
        op = op.lower()
        if engine is None:
            return error(op_id, "engine indisponível: arquivos de dados inválidos")

        if op == "put":
            key = parse_key(req)
            if "value" not in req:
                raise RequestError("campo 'value' ausente")
            engine.put(key, encode_value(req["value"]))
            return {"id": op_id, "status": "ok"}

        if op == "get":
            raw = engine.get(parse_key(req))
            if raw is None:
                return {"id": op_id, "status": "not_found"}
            return {"id": op_id, "status": "ok", "value": decode_value(raw)}

        if op == "delete":
            if engine.delete(parse_key(req)):
                return {"id": op_id, "status": "ok"}
            return {"id": op_id, "status": "not_found"}

        if op == "verify":
            problems = engine.verify()
            if not problems:
                return {"id": op_id, "status": "ok"}
            return error(op_id, "falha de integridade: " + "; ".join(problems))

        raise RequestError("operação desconhecida: %r" % op)
    except RequestError as exc:
        return error(op_id, str(exc))
    except (CorruptionError, struct.error) as exc:
        # struct.error: leitura binária com menos bytes que o esperado.
        return error(op_id, "dados corrompidos: %s" % exc)
    except (OSError, ValueError) as exc:
        return error(op_id, "erro de E/S: %s" % exc)
