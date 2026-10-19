# ADR 0004 — Formato do registro e CRC

**Status:** aceito

```
crc32c u32 | tipo u8 | key u64 | vlen u32 | value
```

- **CRC32C (Castagnoli)** em vez de IEEE: mesma API em Go, aceleração por hardware (SSE4.2/ARMv8), melhor
  detecção de erros em rajada. Não é criptográfico — protege contra corrupção acidental, não adversarial.
- O CRC vem **primeiro** e cobre **tipo, key, vlen e valor**: um bit flip no `vlen` ou na chave também é
  detectado, e a tombstone é protegida da mesma forma.
- `key` é `u64` (suposição A3); `vlen` é `u32` com teto de 1 GiB para que um `vlen` corrompido nunca
  provoque alocação gigante.
- Cada segmento começa com **magic + versão** (P4); o `MANIFEST` também carrega a versão. A Entrega 2 pode
  incrementar a versão e adicionar tipos de registro ou blocos sem ambiguidade.
- Overhead: 17 B por registro + 16 B por segmento.
