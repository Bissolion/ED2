# ED2 — Adaptive Storage Engine (Entrega 1: Persistent Storage Engine)

Key-value store persistente: log append-only segmentado + índice hash em memória (estilo Bitcask),
com CRC32C por registro, recuperação após crash e CLI com protocolo JSONL.
Só biblioteca padrão do Go — sem DBMS embutido.

## Build e testes (um comando)

```sh
make            # gofmt/vet + build (bin/) + todos os testes
make test-short # versão rápida com -race
```

Requer Go ≥ 1.24.

## Uso

```sh
bin/ed2 init   --data-dir /tmp/db
bin/ed2gen --seed 7 --ops 100000 --keys 10000 --dist zipf > /tmp/w.jsonl
bin/ed2 run    --data-dir /tmp/db --input /tmp/w.jsonl --output /tmp/out.jsonl   # ou stdin/stdout
bin/ed2 verify --data-dir /tmp/db        # exit 0 ok, 3 corrupção
bin/ed2 describe
```

`run` aceita `--fsync N` (padrão 1000; `1` = a cada escrita, `0` = só ao sair) e `--segment-bytes`.
Códigos de saída: `0` ok, `1` erro, `2` uso incorreto, `3` corrupção detectada.

Protocolo (uma linha JSON por requisição/resposta, mesma ordem, `id` repetido):

```json
{"id":1,"op":"put","key":42,"value":"abc"}   → {"id":1,"status":"ok"}
{"id":2,"op":"get","key":42}                 → {"id":2,"status":"ok","value":"abc"}
{"id":3,"op":"get","key":43}                 → {"id":3,"status":"not_found"}
{"id":4,"op":"delete","key":42}              → {"id":4,"status":"ok"}
```

⚠️ O formato exato do ED2Bench ainda não é conhecido: o contrato acima é uma **suposição**
(ver `docs/SPEC.md`, A1–A6); está isolado em `internal/protocol`.

## Documentação

| | |
|---|---|
| [`docs/SPEC.md`](docs/SPEC.md) | Constituição, requisitos R1–R10, suposições |
| [`docs/PLAN.md`](docs/PLAN.md) | Formato em disco, fluxos, recuperação, rastreabilidade |
| [`docs/adr/`](docs/adr/) | ADRs 0001–0004 |
| [`docs/REPORT.md`](docs/REPORT.md) | Resultados experimentais, limitações, AI-Assisted Engineering |
| [`docs/bench-results.md`](docs/bench-results.md) | Saída bruta de `ed2bench` (reproduzível: `make bench`) |
