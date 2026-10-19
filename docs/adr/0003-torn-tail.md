# ADR 0003 — Tratamento do tail corrompido

**Status:** aceito

## Contexto
Uma escrita interrompida deixa um registro truncado (ou com CRC errado) **no fim** do último segmento.
Mas um bit flip no meio do arquivo também produz um CRC errado, e apagar dados válidos que vêm depois
seria perda silenciosa (viola P3).

## Decisão
Distinguir pela posição:
- Registro truncado, ou registro com CRC inválido **que termina exatamente no EOF** do **último**
  segmento → é uma escrita interrompida: `truncate` + `fsync` até o fim do último registro válido.
- Qualquer outra invalidez (CRC ruim com dados depois, vlen > 1 GiB, header ruim, segmento selado
  inválido) → `Open` falha com `ErrCorrupt` e **não modifica nenhum arquivo**; `verify` lista os problemas.

`verify` nunca modifica o data dir; a cauda recuperável aparece como *warning*.

## Risco conhecido e mitigação
Um bit flip no campo `vlen` de um registro **no meio** do último segmento, que o faça apontar além do
EOF, é indistinguível de uma escrita truncada (o CRC só pode ser conferido com o corpo). O engine
trataria o trecho como cauda e cortaria também os registros válidos que vêm depois.

Mitigação: antes de qualquer `truncate`, os bytes removidos (até 64 MiB) são copiados para
`lost-seg-NNNNNN-<offset>.bin` no data dir, e `ed2 run` imprime no stderr quantos bytes foram cortados.
A perda deixa de ser silenciosa e recuperável manualmente. Um `vlen` corrompido **para além de 1 GiB**
é tratado como corrupção (`ErrCorrupt`), não como cauda. Corrupção de `vlen` para um valor menor ou
em segmentos selados é sempre detectada pelo CRC.

Segmentos selados são sempre fsync-ados antes de o próximo existir, então truncamento neles nunca é
um crash legítimo.

## Alternativa descartada
Truncar sempre no primeiro CRC inválido (simples, porém perde silenciosamente tudo que vier depois).
