# ADR 0001 — Log append-only + índice hash em memória (vs. heap file vs. hash em disco)

**Status:** aceito

## Contexto
Precisamos de `PUT/GET/DELETE` duráveis, valores de tamanho variável, recuperação simples após crash,
e um formato que sirva de base para a LSM das Entregas 2 e 3.

## Opções
| Opção | Escrita | Leitura | Crash safety | Evolução p/ LSM |
|---|---|---|---|---|
| **Log append-only + índice em RAM (Bitcask)** | sequencial, 1 `write` | 1 `pread` | prefixo válido; basta truncar a cauda | o log vira WAL/segmento |
| Heap file com slots/páginas | escrita aleatória, fragmentação, valores variáveis exigem alocador | 1 `pread` | precisa de WAL/shadow para atomicidade | pouca |
| Hash table em disco | escrita aleatória, rehash caro | 1–2 `pread` | precisa de WAL | pouca |

## Decisão
Log append-only segmentado com índice hash em memória.

## Consequências
- (+) Escrita sequencial e crash safety quase de graça (P1, P2).
- (+) O índice guarda só metadados: dataset maior que a RAM, desde que as *chaves* caibam (R8).
- (−) O log cresce com overwrites/deletes; **não há compactação** na Entrega 1 (limitação documentada).
- (−) Tempo de abertura é linear no tamanho do log (medido em `REPORT.md` §3).
- (−) RAM é proporcional ao número de chaves; mitigação em `PLAN.md` (índice compacto / em disco).
