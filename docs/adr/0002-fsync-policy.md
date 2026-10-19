# ADR 0002 — Política de fsync

**Status:** aceito (revisar quando o ED2Bench definir o modelo de falha)

## Contexto
`fsync` por escrita é seguro contra queda de energia mas ~100× mais lento (ver `REPORT.md` §2).
Os dois modelos de falha são distintos:

| Falha | O que protege |
|---|---|
| Morte do processo (`kill -9`, panic) | `write(2)` já ter retornado — o page cache do SO sobrevive |
| Queda de energia / crash do SO | `fsync` |

## Decisão
1. **P2:** nenhuma resposta `ok` é emitida antes de `write(2)` do registro completo ter retornado.
   Assim todo `ok` sobrevive à morte do processo, qualquer que seja a política de `fsync`.
2. `fsync` é configurável com `ed2 run --fsync N` (biblioteca: `Options.SyncEvery`):
   `1` = a cada escrita, `N` = a cada N escritas, `0` = só ao fechar, ao rolar segmento e na recuperação.
   **Padrão: 1000.** Sempre há `fsync` no encerramento normal e antes de selar um segmento.
3. Criação de segmento e `MANIFEST` sempre usam `fsync` (arquivo + diretório).

## Consequências
- Com `--fsync N > 1`, uma queda de energia pode perder até N escritas já confirmadas — mas, como o
  log é append-only com CRC, o resultado continua sendo um **prefixo válido** (cauda cortada na abertura).
- Se o ED2Bench exigir durabilidade contra queda de energia por operação, usar `--fsync 1`.
