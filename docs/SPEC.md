# SPEC — ED2 Persistent Storage Engine (Entrega 1)

Spec-Driven Development: this document is the source of truth for *what* the engine does.
The *how* lives in [`PLAN.md`](PLAN.md) and the ADRs in [`adr/`](adr/).

## Constituição

| | Princípio | Onde é imposto |
|---|---|---|
| P1 | Correção antes de desempenho | Testes diferenciais e de crash rodam antes de qualquer benchmark |
| P2 | Nenhum `ok` de escrita antes de o dado estar no formato durável | `Put`/`Delete` só retornam após `write(2)` do registro completo; a resposta só é emitida depois (ADR 0002) |
| P3 | Todo registro tem checksum; nada corrompido é devolvido em silêncio | CRC32C por registro, validado em `Get`, na abertura e no `verify` |
| P4 | Formato versionado | Magic + versão no header de cada segmento e no `MANIFEST` |
| P5 | Sem SQLite/RocksDB/LevelDB etc. | Só a biblioteca padrão do Go (`go.mod` sem dependências) |
| P6 | Experimentos reproduzíveis | `ed2gen`/`ed2bench` registram seed, comando e versão |
| P7 | Decisões em ADRs | [`adr/`](adr/) |

## Requisitos

| ID | Requisito | Critério de aceite | Verificação (teste) |
|---|---|---|---|
| R1 | `PUT(key, value)` substitui o valor existente | GET devolve o último valor | `TestPutGetDeleteOverwrite`, `TestDifferentialAgainstOracle` |
| R2 | `GET(key)` | `ok`+valor ou `not_found` | idem; `TestContract` |
| R3 | `DELETE(key)` | GET → `not_found`, inclusive após reinício | `TestPersistenceAcrossReopenWithSegmentRolls`, `TestContract` |
| R4 | Valores de tamanho variável | 0 B, 1 B, 4 KB, 1 MB, 8 MB | `TestValueSizes`, `TestContract` (1 MiB via CLI) |
| R5 | Persistência | Fechar/reabrir preserva o estado exato | `TestDifferentialAgainstOracle` (reinícios aleatórios) |
| R6 | Integridade básica | `verify` detecta bit flip e sai com código 3 | `TestEveryBitFlipInEveryByteIsDetected`, `TestMidFileBitFlipIsNeverSilent`, `TestVerifyDetectsBitFlip` |
| R7 | Recuperação após crash | Após `kill -9`, o estado é um prefixo válido das operações e inclui todas as confirmadas | `TestCrashKill9`, `TestTruncatedTailIsRecovered` |
| R8 | Dataset maior que a RAM | Heap não cresce com o tamanho dos valores | `TestMemoryDoesNotGrowWithValueSize`, `TestRunStreamsLargeWorkload` |
| R9 | CLI `init`, `run`, `verify`, `describe` | Contrato JSONL, `id` repetido na resposta | `TestContract`, `TestDescribe`, `TestInitTwiceAndRunUninitialized` |
| R10 | Sem DBMS embutido | Revisão de dependências | `go.mod` sem `require` |

## Contrato do protocolo (suposição — revisar com o ED2Bench)

Entrada: uma linha JSON por requisição. Saída: uma linha JSON por requisição, **na mesma ordem**.
Linhas em branco são ignoradas.

```jsonc
{"id": 1, "op": "put",    "key": 42, "value": "texto"}   // -> {"id":1,"status":"ok"}
{"id": 2, "op": "get",    "key": 42}                      // -> {"id":2,"status":"ok","value":"texto"}
{"id": 3, "op": "get",    "key": 43}                      // -> {"id":3,"status":"not_found"}
{"id": 4, "op": "delete", "key": 42}                      // -> {"id":4,"status":"ok"}
{"id": 5, "op": "scan"}                                   // -> {"id":5,"status":"error","error":"unsupported op \"scan\""}
```

- `id` é copiado *verbatim* (número, string ou qualquer JSON); ausente → ausente na resposta.
- Erros de protocolo (linha malformada, op desconhecida, chave inválida, `put` sem `value`) viram
  `{"status":"error","error":"..."}` **sem derrubar o processo**.
- `describe` imprime um objeto JSON com metadados do engine.

## Suposições registradas (pontos em aberto)

| # | Ponto em aberto | Suposição adotada | Onde mudar |
|---|---|---|---|
| A1 | `DELETE` de chave inexistente | `ok` (idempotente), nenhum registro gravado | `protocol.handle` |
| A2 | `scan` na Entrega 1 | `error` com mensagem "unsupported op" | `protocol.handle` |
| A3 | Tipo de chave | inteiro sem sinal de 64 bits (número JSON ou string decimal) | `protocol.parseKey` |
| A4 | Tipo de valor | string UTF-8 (inclui `""`), até 1 GiB; sem base64 | `protocol.request` |
| A5 | Limites de RAM/disco, política de `fsync`, ambiente | Sem limite conhecido; `fsync` a cada 1000 escritas (`--fsync N`); execução local | flags de `run` |
| A6 | Nomes dos campos/status (`op`, `key`, `value`, `status`, `error`) | Os do exemplo acima | `internal/protocol` |

## Fora do escopo da Entrega 1

`scan`/range queries, compactação, índice em disco, concorrência de múltiplos escritores.
O crescimento do log com updates/deletes é uma **limitação conhecida** (ver `REPORT.md`).
