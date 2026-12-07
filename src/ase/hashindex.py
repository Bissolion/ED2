"""Índice hash em disco (index.idx): chave -> offset do registro em data.log.

É uma tabela hash com endereçamento aberto e sondagem linear, gravada
inteira em arquivo. Cada operação lê/escreve apenas os slots visitados
(seek + read/write), então o índice NÃO precisa caber na RAM.

Formato
-------
Cabeçalho (48 bytes):
    magic      8s   b"ASEIDX01"
    version    u32  1
    clean      u32  1 = fechado normalmente, 0 = aberto/em uso
    nslots     u64  número de slots (potência de 2)
    used       u64  slots ocupados
    deleted    u64  slots marcados como removidos
    log_size   u64  tamanho de data.log quando o índice foi fechado

Cada slot (17 bytes):
    state   u8   0 = vazio, 1 = ocupado, 2 = removido
    key     u64
    offset  u64

Quando (ocupados + removidos) passa de 70% dos slots, a tabela é
reconstruída em um arquivo novo (rehash): com o dobro de slots se mais da
metade da carga for de slots ocupados, ou com o mesmo tamanho se a carga for
quase toda de slots removidos (só limpa as marcas de remoção), lendo a
tabela antiga sequencialmente em blocos.
"""

import os
import struct

from .errors import CorruptionError

IDX_MAGIC = b"ASEIDX01"
IDX_VERSION = 1
IDX_HEADER = struct.Struct("<8sIIQQQQ")
SLOT = struct.Struct("<BQQ")

EMPTY = 0
USED = 1
DELETED = 2

INITIAL_SLOTS = 1024
MAX_LOAD = 0.70
SCAN_CHUNK_SLOTS = 4096

MASK64 = 0xFFFFFFFFFFFFFFFF


def hash_key(key):
    """Finalizador do splitmix64: espalha bem chaves sequenciais."""
    z = (key + 0x9E3779B97F4A7C15) & MASK64
    z = ((z ^ (z >> 30)) * 0xBF58476D1CE4E5B9) & MASK64
    z = ((z ^ (z >> 27)) * 0x94D049BB133111EB) & MASK64
    return z ^ (z >> 31)


class HashIndex:
    def __init__(self, path, nslots=INITIAL_SLOTS, create=False):
        self.path = path
        if create:
            self._create(path, nslots)
        self.file = open(path, "r+b")
        self._read_header()

    # --------------------------------------------------------------- arquivo
    @staticmethod
    def _create(path, nslots):
        with open(path, "wb") as f:
            f.write(IDX_HEADER.pack(IDX_MAGIC, IDX_VERSION, 1, nslots, 0, 0, 0))
            # Slots vazios = bytes zero. truncate cria o arquivo esparso.
            f.truncate(IDX_HEADER.size + nslots * SLOT.size)

    def _read_header(self):
        self.file.seek(0)
        raw = self.file.read(IDX_HEADER.size)
        if len(raw) != IDX_HEADER.size:
            raise CorruptionError("index.idx: cabeçalho incompleto")
        magic, version, clean, nslots, used, deleted, log_size = IDX_HEADER.unpack(raw)
        if magic != IDX_MAGIC:
            raise CorruptionError("index.idx: assinatura (magic) inválida")
        if version != IDX_VERSION:
            raise CorruptionError("index.idx: versão %d não suportada" % version)
        if nslots == 0 or nslots & (nslots - 1):
            raise CorruptionError("index.idx: número de slots inválido (%d)" % nslots)
        self.file.seek(0, os.SEEK_END)
        if self.file.tell() != IDX_HEADER.size + nslots * SLOT.size:
            raise CorruptionError("index.idx: tamanho do arquivo não bate com o cabeçalho")
        if clean not in (0, 1):
            raise CorruptionError("index.idx: flag clean inválida (%d)" % clean)
        if used + deleted > nslots:
            raise CorruptionError(
                "index.idx: contadores inválidos (%d ocupados + %d removidos > %d slots)"
                % (used, deleted, nslots)
            )
        self.clean = clean
        self.nslots = nslots
        self.used = used
        self.deleted = deleted
        self.log_size = log_size

    def write_header(self, clean, log_size=None):
        if log_size is not None:
            self.log_size = log_size
        self.clean = clean
        self.file.seek(0)
        self.file.write(
            IDX_HEADER.pack(
                IDX_MAGIC, IDX_VERSION, clean, self.nslots,
                self.used, self.deleted, self.log_size,
            )
        )

    # ----------------------------------------------------------------- slots
    def _slot_pos(self, i):
        return IDX_HEADER.size + i * SLOT.size

    def _read_slot(self, i):
        self.file.seek(self._slot_pos(i))
        raw = self.file.read(SLOT.size)
        if len(raw) != SLOT.size:
            raise CorruptionError("index.idx: slot %d incompleto (arquivo truncado)" % i)
        return SLOT.unpack(raw)

    def _write_slot(self, i, state, key, offset):
        self.file.seek(self._slot_pos(i))
        self.file.write(SLOT.pack(state, key, offset))

    def _probe(self, key):
        """Devolve (slot_encontrado | None, offset | None, primeiro_slot_livre)."""
        mask = self.nslots - 1
        i = hash_key(key) & mask
        first_free = None
        for _ in range(self.nslots):
            state, k, off = self._read_slot(i)
            if state == EMPTY:
                return None, None, (i if first_free is None else first_free)
            if state == USED and k == key:
                return i, off, None
            if state == DELETED and first_free is None:
                first_free = i
            elif state not in (USED, DELETED):
                raise CorruptionError("index.idx: estado inválido no slot %d" % i)
            i = (i + 1) & mask
        return None, None, first_free

    # -------------------------------------------------------------- operações
    def get(self, key):
        _, off, _ = self._probe(key)
        return off

    def put(self, key, offset):
        slot, _, free = self._probe(key)
        if slot is not None:
            self._write_slot(slot, USED, key, offset)
            return
        if free is None:  # não deveria acontecer com carga <= 70%
            raise CorruptionError("index.idx: tabela cheia")
        state, _, _ = self._read_slot(free)
        if state == DELETED:
            self.deleted -= 1
        self._write_slot(free, USED, key, offset)
        self.used += 1
        if (self.used + self.deleted) > self.nslots * MAX_LOAD:
            self._resize()

    def remove(self, key):
        slot, _, _ = self._probe(key)
        if slot is None:
            return False
        self._write_slot(slot, DELETED, key, 0)
        self.used -= 1
        self.deleted += 1
        return True

    def count_states(self):
        """Conta (ocupados, removidos) percorrendo a tabela inteira em blocos."""
        used = deleted = 0
        i = 0
        while i < self.nslots:
            n = min(SCAN_CHUNK_SLOTS, self.nslots - i)
            self.file.seek(self._slot_pos(i))
            raw = self.file.read(n * SLOT.size)
            if len(raw) != n * SLOT.size:
                raise CorruptionError("index.idx: arquivo truncado no slot %d" % i)
            for j in range(n):
                state = raw[j * SLOT.size]
                if state == USED:
                    used += 1
                elif state == DELETED:
                    deleted += 1
                elif state != EMPTY:
                    raise CorruptionError("index.idx: estado inválido no slot %d" % (i + j))
            i += n
        return used, deleted

    def iter_used(self):
        """Percorre os slots ocupados em ordem, lendo em blocos."""
        i = 0
        while i < self.nslots:
            n = min(SCAN_CHUNK_SLOTS, self.nslots - i)
            self.file.seek(self._slot_pos(i))
            raw = self.file.read(n * SLOT.size)
            if len(raw) != n * SLOT.size:
                raise CorruptionError("index.idx: arquivo truncado no slot %d" % i)
            for j in range(n):
                state, key, off = SLOT.unpack_from(raw, j * SLOT.size)
                if state == USED:
                    yield i + j, key, off
                elif state not in (EMPTY, DELETED):
                    raise CorruptionError("index.idx: estado inválido no slot %d" % (i + j))
            i += n

    def _resize(self):
        # Se a maior parte da carga for de slots removidos, basta limpar;
        # senão dobra o tamanho.
        new_n = self.nslots * 2 if self.used > self.nslots * MAX_LOAD / 2 else self.nslots
        tmp_path = self.path + ".tmp"
        self._create(tmp_path, new_n)
        new = HashIndex(tmp_path)
        for _, key, off in self.iter_used():
            new.put(key, off)
        new.write_header(clean=0, log_size=self.log_size)
        new.sync()
        new.file.close()
        self.file.close()
        os.replace(tmp_path, self.path)
        self.file = open(self.path, "r+b")
        self._read_header()

    def sync(self):
        self.file.flush()
        os.fsync(self.file.fileno())

    def close(self):
        if not self.file.closed:
            self.file.close()
