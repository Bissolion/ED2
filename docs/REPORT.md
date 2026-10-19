# Relatório — Entrega 1

Arquitetura, requisitos e decisões estão em [`SPEC.md`](SPEC.md), [`PLAN.md`](PLAN.md) e [`adr/`](adr/).
Números brutos: [`bench-results.md`](bench-results.md) (`make bench`, seed 42, Go 1.24, 4 vCPUs, VM com disco virtual;
valores absolutos mudam com o hardware — as *proporções* são o que importa).

## 1. Verificação

| Requisito | Evidência |
|---|---|
| R1–R5 | Teste diferencial contra oracle (`map`): 5 distribuições × 5 seeds × 4000 ops, com reinícios aleatórios e segmentos de 64 KiB (força rolagem), mais `verify` no final |
| R6 | Bit flip (3 posições de bit) em **cada byte** de um log pequeno é detectado; flip no meio faz `Open` falhar sem alterar o arquivo; flip após `Open` é pego por `Get` |
| R7 | 40 execuções de `kill -9` em pontos aleatórios (metade em lockstep, metade em pipeline, valores até 100 KB): o estado reaberto é sempre um prefixo das operações emitidas e nunca menor que o número de respostas já recebidas. Truncamento do último registro em **todos** os offsets possíveis |
| R8 | Escrita de 400 MiB em valores de 1 MiB com heap vivo < 48 MiB; workload de 200 mil linhas processado em streaming |
| R9 | `TestContract` cobre ids string/número/ausente, erros de protocolo sem derrubar o processo, valor vazio, 1 MiB, UTF-8 e `\u0000` |
| R10 | `go.mod` sem dependências |

## 2. Resultados experimentais

**Throughput** (200k PUT + 200k GET, valores de 256 B, fsync a cada 1000): ~270–330 k PUT/s em todas as
distribuições (a escrita é sequencial, então a distribuição de chaves quase não importa); GET varia de
~310 k/s (uniforme) a ~700 k/s (sequencial) porque o page cache e a localidade ajudam.

**fsync** (ADR 0002): `fsync` a cada escrita custa ~100× (3,3 k vs. ~345 k PUT/s a cada 1000). É o
principal trade-off de desempenho × durabilidade contra queda de energia; a morte do processo é coberta
em qualquer configuração porque o `ok` só sai depois do `write(2)`.

**Recuperação** é linear no tamanho do log: ~1,2–1,5 GB/s, ou 0,84 s para 1 GiB. Aceitável para a Entrega 1;
é o argumento para checkpoints/hint files ou para o índice persistido na Entrega 2.

**Memória**: o índice custa **~80 B por chave** (1 M chaves → 80 MiB de heap), bem acima dos 16–24 B
estimados no plano — o overhead do `map` do Go domina. Valores não ocupam RAM (64 KiB × 4000 = 250 MiB em
disco, 0,5 MiB de heap). Se o ED2Bench impuser limite apertado de chaves, o plano de contingência continua
valendo: índice compacto em arrays com open addressing (≈16–24 B/chave) ou índice em disco.

## 3. Limitações conhecidas

1. **Sem compactação** (T5.2): 1 M de overwrites em 10 mil chaves ocupa 138 MiB para ~1,4 MiB de dados vivos;
   deletar tudo não devolve espaço. Compactação fica para a Entrega 2/3 (ou versão mínima sob "pressão de
   armazenamento").
2. RAM proporcional ao número de chaves (§2).
3. Abertura O(tamanho do log).
4. `scan` não suportado.
5. Risco residual do ADR 0003: `vlen` corrompido no meio do último segmento pode ser lido como cauda;
   os bytes cortados são preservados em `lost-seg-*.bin`.
6. Contrato JSONL baseado em suposições (SPEC A1–A6) até o ED2Bench sair.
7. Um escritor por data-dir (flock); sem concorrência interna.
8. Fault injection cobre truncamento, bit flip, arquivo vazio/lixo e segmento/manifest ausentes;
   **não** simula queda de energia real (perda de páginas não sincronizadas) — só morte de processo.

## 4. AI-Assisted Engineering (esboço)

- O plano SDD (constituição → spec → plano → tarefas) foi dado ao assistente, que implementou fase a fase
  mantendo rastreabilidade requisito → teste (`SPEC.md`).
- **Revisão crítica que mudou o design:** ao revisar a lógica de recuperação, o próprio assistente encontrou
  um caso em que o plano original perdia dados em silêncio (vlen corrompido no meio do arquivo parecendo
  cauda truncada). Resultado: arquivo de resgate + ADR 0003 reescrito com o risco explícito.
- **Hipótese que os números refutaram:** o plano estimava 16–24 B/chave; a medição deu ~80 B. Registrado
  como está, sem ajustar a estimativa.
- Todo teste foi verificado não-vacuoso (ex.: o teste de crash registra `sent/acked/prefixo recuperado`
  e mostra mortes em pontos variados e prefixos recuperados maiores que os confirmados).
- A decidir pela equipe antes da defesa: o que cada integrante validou manualmente (a divisão A/B/C do plano).
