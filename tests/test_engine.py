"""Testes do grupo. Executam o engine pelo run.sh, como o corretor fará.

Uso: python3 -m unittest discover -s tests -v
"""

import json
import os
import random
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
RUN = str(ROOT / "run.sh")
PUBLIC = ROOT / "workloads" / "public"


class EngineTestCase(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="ase-test-"))
        self.data = self.tmp / "data"
        self.n = 0

    def tearDown(self):
        shutil.rmtree(self.tmp, ignore_errors=True)

    def run_ops(self, ops, raw_lines=None, expect_code=0):
        """Executa uma lista de operações em um processo novo do engine."""
        self.n += 1
        inp = self.tmp / ("in%d.jsonl" % self.n)
        out = self.tmp / ("out%d.jsonl" % self.n)
        lines = raw_lines if raw_lines is not None else [json.dumps(o, ensure_ascii=False) for o in ops]
        inp.write_text("\n".join(lines) + "\n", encoding="utf-8")
        proc = subprocess.run(
            [RUN, "--data-dir", str(self.data), "--input", str(inp), "--output", str(out)],
            capture_output=True, text=True,
        )
        self.assertEqual(proc.returncode, expect_code, proc.stderr)
        return [json.loads(l) for l in out.read_text(encoding="utf-8").splitlines() if l.strip()]

    def assertVerifyOk(self):
        self.assertEqual(self.run_ops([{"id": 1, "op": "verify"}]), [{"id": 1, "status": "ok"}])


class TestBasico(EngineTestCase):
    def test_workload_publico(self):
        for name in ("persistence-setup", "persistence-restart"):
            ops = [json.loads(l) for l in (PUBLIC / (name + ".jsonl")).read_text().splitlines() if l.strip()]
            exp = [json.loads(l) for l in (PUBLIC / (name + ".expected.jsonl")).read_text().splitlines() if l.strip()]
            self.assertEqual(self.run_ops(ops), exp)

    def test_get_inexistente_em_diretorio_vazio(self):
        self.assertEqual(self.run_ops([{"id": 1, "op": "get", "key": 5}]),
                         [{"id": 1, "status": "not_found"}])

    def test_sobrescrita_varias_vezes(self):
        ops = [{"id": i, "op": "put", "key": 7, "value": "v%d" % i} for i in range(1, 51)]
        ops.append({"id": 51, "op": "get", "key": 7})
        self.assertEqual(self.run_ops(ops)[-1], {"id": 51, "status": "ok", "value": "v50"})
        self.assertEqual(self.run_ops([{"id": 1, "op": "get", "key": 7}]),
                         [{"id": 1, "status": "ok", "value": "v50"}])
        self.assertVerifyOk()

    def test_delete_inexistente_e_duplo(self):
        r = self.run_ops([
            {"id": 1, "op": "delete", "key": 1},
            {"id": 2, "op": "put", "key": 1, "value": "x"},
            {"id": 3, "op": "delete", "key": 1},
            {"id": 4, "op": "delete", "key": 1},
            {"id": 5, "op": "get", "key": 1},
        ])
        self.assertEqual([x["status"] for x in r], ["not_found", "ok", "ok", "not_found", "not_found"])

    def test_reinsercao_apos_reinicio(self):
        self.run_ops([{"id": 1, "op": "put", "key": 3, "value": "a"},
                      {"id": 2, "op": "delete", "key": 3}])
        self.assertEqual(self.run_ops([{"id": 1, "op": "get", "key": 3}])[0]["status"], "not_found")
        self.run_ops([{"id": 1, "op": "put", "key": 3, "value": "b"}])
        self.assertEqual(self.run_ops([{"id": 1, "op": "get", "key": 3}]),
                         [{"id": 1, "status": "ok", "value": "b"}])
        self.assertVerifyOk()

    def test_valores_de_tamanhos_diferentes(self):
        values = ["", "a", "ç" * 300, "😀 emoji", "x" * 1_000_000, "linha1\nlinha2\t\"aspas\""]
        ops = [{"id": i, "op": "put", "key": i, "value": v} for i, v in enumerate(values)]
        self.run_ops(ops)
        got = self.run_ops([{"id": i, "op": "get", "key": i} for i in range(len(values))])
        self.assertEqual([g["value"] for g in got], values)
        self.assertVerifyOk()

    def test_chaves_limite_uint64(self):
        r = self.run_ops([
            {"id": 1, "op": "put", "key": 0, "value": "zero"},
            {"id": 2, "op": "put", "key": 2 ** 64 - 1, "value": "max"},
        ])
        self.assertEqual([x["status"] for x in r], ["ok", "ok"])
        r = self.run_ops([{"id": 1, "op": "get", "key": 0}, {"id": 2, "op": "get", "key": 2 ** 64 - 1}])
        self.assertEqual([x["value"] for x in r], ["zero", "max"])


class TestErros(EngineTestCase):
    def test_requisicoes_invalidas_nao_derrubam_o_engine(self):
        lines = [
            '{"id": 1, "op": "put", "key": -1, "value": "x"}',
            '{"id": 2, "op": "put", "key": 18446744073709551616, "value": "x"}',
            '{"id": 3, "op": "put", "key": "10", "value": "x"}',
            '{"id": 4, "op": "put", "key": 1.5, "value": "x"}',
            '{"id": 5, "op": "put", "key": true, "value": "x"}',
            '{"id": 6, "op": "put", "key": 1}',
            '{"id": 7, "op": "explode", "key": 1}',
            'isto não é json',
            '{"id": 9, "op": "get"}',
            '{"id": 10, "op": "put", "key": 1, "value": "ok"}',
            '{"id": 11, "op": "get", "key": 1}',
        ]
        r = self.run_ops(None, raw_lines=lines)
        self.assertEqual(len(r), 11)
        for resp in r[:9]:
            self.assertEqual(resp["status"], "error")
            self.assertTrue(resp["message"])
        self.assertEqual(r[9], {"id": 10, "status": "ok"})
        self.assertEqual(r[10], {"id": 11, "status": "ok", "value": "ok"})
        self.assertVerifyOk()

    def test_verify_detecta_byte_alterado(self):
        self.run_ops([{"id": 1, "op": "put", "key": 1, "value": "conteudo-importante"}])
        log = self.data / "data.log"
        raw = bytearray(log.read_bytes())
        pos = raw.find(b"importante")
        raw[pos] ^= 0xFF
        log.write_bytes(bytes(raw))
        r = self.run_ops([{"id": 1, "op": "verify"}, {"id": 2, "op": "get", "key": 1}])
        self.assertEqual(r[0]["status"], "error")
        self.assertIn("CRC", r[0]["message"])
        self.assertEqual(r[1]["status"], "error")

    def test_operacao_sem_id_nao_e_executada(self):
        r = self.run_ops(None, raw_lines=[
            '{"op": "put", "key": 1, "value": "sem-id"}',
            '{"id": 2, "op": "get", "key": 1}',
        ])
        self.assertEqual(r[0]["status"], "error")
        self.assertIsNone(r[0]["id"])
        self.assertIn("id", r[0]["message"])
        self.assertEqual(r[1], {"id": 2, "status": "not_found"})

    def test_verify_detecta_contador_de_removidos_errado(self):
        self.run_ops([{"id": 1, "op": "put", "key": 1, "value": "x"}])
        idx = self.data / "index.idx"
        raw = bytearray(idx.read_bytes())
        # Cabeçalho: magic 8 + versão 4 + clean 4 + nslots 8 + used 8 -> deleted no byte 32.
        raw[32] = 5
        idx.write_bytes(bytes(raw))
        r = self.run_ops([{"id": 1, "op": "verify"}])
        self.assertEqual(r[0]["status"], "error")
        self.assertIn("removidos", r[0]["message"])

    def test_cabecalho_destruido_gera_erro_claro(self):
        self.run_ops([{"id": 1, "op": "put", "key": 1, "value": "x"}])
        (self.data / "data.log").write_bytes(b"lixo")
        r = self.run_ops([{"id": 1, "op": "get", "key": 1}, {"id": 2, "op": "verify"}], expect_code=1)
        self.assertEqual([x["status"] for x in r], ["error", "error"])


class TestPersistenciaEEscala(EngineTestCase):
    def test_indice_apagado_e_reconstruido(self):
        self.run_ops([{"id": i, "op": "put", "key": i, "value": str(i)} for i in range(100)])
        os.remove(self.data / "index.idx")
        r = self.run_ops([{"id": 1, "op": "get", "key": 42}])
        self.assertEqual(r, [{"id": 1, "status": "ok", "value": "42"}])
        self.assertVerifyOk()

    def test_indice_desatualizado_e_reconstruido(self):
        # Simula um processo que morreu: índice sem a marca de "fechado".
        self.run_ops([{"id": 1, "op": "put", "key": 1, "value": "a"}])
        idx = self.data / "index.idx"
        raw = bytearray(idx.read_bytes())
        raw[12:16] = (0).to_bytes(4, "little")  # campo clean = 0
        idx.write_bytes(bytes(raw))
        self.assertEqual(self.run_ops([{"id": 1, "op": "get", "key": 1}]),
                         [{"id": 1, "status": "ok", "value": "a"}])

    def test_aleatorio_com_varios_reinicios(self):
        """Compara o engine com um dict ao longo de 5 processos (força rehash)."""
        rng = random.Random(42)
        keys = [rng.randrange(2 ** 64) for _ in range(3000)]
        model = {}
        op_id = 0
        for _ in range(5):
            ops, expected = [], []
            for _ in range(4000):
                op_id += 1
                k = rng.choice(keys)
                r = rng.random()
                if r < 0.5:
                    v = "v%d" % op_id * rng.randint(0, 5)
                    model[k] = v
                    ops.append({"id": op_id, "op": "put", "key": k, "value": v})
                    expected.append({"id": op_id, "status": "ok"})
                elif r < 0.8:
                    ops.append({"id": op_id, "op": "get", "key": k})
                    expected.append({"id": op_id, "status": "ok", "value": model[k]}
                                    if k in model else {"id": op_id, "status": "not_found"})
                else:
                    ops.append({"id": op_id, "op": "delete", "key": k})
                    expected.append({"id": op_id, "status": "ok" if k in model else "not_found"})
                    model.pop(k, None)
            self.assertEqual(self.run_ops(ops), expected)
            self.assertVerifyOk()


if __name__ == "__main__":
    unittest.main()
