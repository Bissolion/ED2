# PLAN — como a Entrega 1 está construída

## Layout em disco

```
data-dir/
  MANIFEST          {"format_version":1,"active_segment":N}   (escrita atômica: tmp + fsync + rename)
  LOCK              flock exclusivo: um processo por data-dir
  seg-000001.log    segmentos append-only, ids contíguos 1..N
```

```
segmento : "ED2SEG\0\0" (8 B) | versão u32 | reservado u32 | registro*
registro : crc32c u32 | tipo u8 (1=put, 2=del) | key u64 | vlen u32 | value (vlen B)
```

Little-endian. O CRC32C cobre tudo depois do próprio campo CRC (tipo, key, vlen, value).
`DELETE` grava uma *tombstone* (tipo 2, `vlen = 0`).

## Fluxos

- **PUT/DELETE**: monta o registro, `WriteAt` no fim do segmento ativo, atualiza o índice
  `key → (segmento, offset, vlen)`. O segmento rola ao passar de `--segment-bytes` (padrão 256 MiB):
  fsync do antigo → cria o novo (+fsync do arquivo e do diretório) → atualiza o `MANIFEST`.
- **GET**: índice → `ReadAt(header+valor)` → valida CRC, tipo, chave e tamanho → devolve.
- **Abertura**: lê o `MANIFEST`, toma o `LOCK`, varre os segmentos em ordem validando cada CRC e
  reconstruindo o índice (último registro de cada chave vence; tombstone remove).
- **verify**: igual à varredura, porém só leitura e tolerante (continua após um CRC ruim quando o
  tamanho do registro ainda é confiável); depois confere cada chave viva relendo o registro indexado.

## Recuperação (ADR 0003)

| Situação encontrada na varredura | Último segmento | Segmentos selados |
|---|---|---|
| Header/corpo truncado no fim | cauda cortada (`truncate` + fsync) | `ErrCorrupt` |
| CRC inválido no **último** registro (termina exatamente no EOF) | cauda cortada | `ErrCorrupt` |
| CRC inválido com mais dados depois | `ErrCorrupt` — **nada é apagado** | `ErrCorrupt` |
| vlen absurdo (> 1 GiB) | `ErrCorrupt` | `ErrCorrupt` |
| Header de segmento inválido | `ErrCorrupt` | `ErrCorrupt` |
| Segmento faltando / `MANIFEST` ilegível ou apontando além do último segmento | `ErrCorrupt` | |
| Último segmento menor que o header (crash ao criá-lo) | header regravado | |

`MANIFEST` apontando para um segmento *anterior* ao último arquivo existente é benigno (crash entre
criar o segmento e atualizar o manifest): o último arquivo vence e o manifest é corrigido.

## Memória

O índice guarda só `(segmento, offset, vlen)` por chave — nunca valores. Um `map[uint64]loc` de Go
custa algumas dezenas de bytes por chave (ver `REPORT.md` §4). Contingência se o ED2Bench impuser
limite apertado de chaves: índice compacto em arrays com open addressing, ou índice em disco na Entrega 2.
O protocolo processa **uma linha por vez**; o tamanho do workload não afeta a memória.

## Estrutura do código

| Caminho | Responsabilidade | Tarefas |
|---|---|---|
| `internal/store/record.go` | codec, CRC, constantes do formato | T1.1 |
| `internal/store/scan.go` | varredura de segmento + classificação de problemas | T1.2, T3.1 |
| `internal/store/engine.go` | Init/Open/Put/Get/Delete, rolagem, manifest, lock, fsync | T1.2–T1.5, T3.1 |
| `internal/store/verify.go` | `verify` | T3.2 |
| `internal/protocol` | JSONL em streaming, despacho, erros | T2.1–T2.3 |
| `cmd/ed2` | CLI `init`/`run`/`verify`/`describe` | T0.3 |
| `internal/workload`, `cmd/ed2gen` | workloads com seed + oracle | T4.1 |
| `cmd/ed2bench` | experimentos | T5.1, T5.2 |

## Rastreabilidade

| Requisito | Tarefas | Verificação |
|---|---|---|
| R1–R3 | T1.3, T2.2 | T4.2 diferencial vs. oracle |
| R4 | T1.5 | `TestValueSizes` |
| R5 | T1.4 | T4.2 com reinícios |
| R6 | T3.2 | T3.4 fault injection |
| R7 | T3.1 | T3.3 `kill -9` |
| R8 | T1.3, T2.1 | T4.3 |
| R9 | T0.3, T2.1–T2.3 | testes de contrato JSONL |
| R10 | T0.1 | `go.mod` |
