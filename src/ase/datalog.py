"""Arquivo de dados append-only (data.log).

Formato
-------
Cabeçalho (16 bytes):
    magic   8s   b"ASELOG01"
    version u32  1
    reserved u32 0

Cada registro:
    rec_magic u32  0xA5E1D00D
    flags     u8   0 = valor, 1 = remoção (tombstone)
    key       u64
    length    u32  tamanho do valor em bytes
    value     length bytes
    crc32     u32  CRC32 de (flags, key, length, value)

Todos os inteiros são little-endian. Registros nunca são reescritos: um PUT
ou DELETE sempre acrescenta um registro novo no final do arquivo.
"""

import os
import struct
import zlib

from .errors import CorruptionError

LOG_MAGIC = b"ASELOG01"
LOG_VERSION = 1
LOG_HEADER = struct.Struct("<8sII")

REC_MAGIC = 0xA5E1D00D
REC_HEADER = struct.Struct("<IBQI")  # magic, flags, key, length
REC_CRC = struct.Struct("<I")
REC_OVERHEAD = REC_HEADER.size + REC_CRC.size

FLAG_VALUE = 0
FLAG_TOMBSTONE = 1

MAX_VALUE_SIZE = 0xFFFFFFFF


def _crc(flags, key, value):
    body = struct.pack("<BQI", flags, key, len(value)) + value
    return zlib.crc32(body) & 0xFFFFFFFF


class Record:
    __slots__ = ("offset", "flags", "key", "value", "size")

    def __init__(self, offset, flags, key, value, size):
        self.offset = offset
        self.flags = flags
        self.key = key
        self.value = value
        self.size = size


class DataLog:
    def __init__(self, path):
        self.path = path
        created = not os.path.exists(path)
        self.file = open(path, "w+b" if created else "r+b")
        if created:
            self.file.write(LOG_HEADER.pack(LOG_MAGIC, LOG_VERSION, 0))
            self.file.flush()
        else:
            self._check_header()
        self.file.seek(0, os.SEEK_END)
        self.size = self.file.tell()

    def _check_header(self):
        self.file.seek(0)
        raw = self.file.read(LOG_HEADER.size)
        if len(raw) != LOG_HEADER.size:
            raise CorruptionError("data.log: cabeçalho incompleto")
        magic, version, _ = LOG_HEADER.unpack(raw)
        if magic != LOG_MAGIC:
            raise CorruptionError("data.log: assinatura (magic) inválida")
        if version != LOG_VERSION:
            raise CorruptionError("data.log: versão %d não suportada" % version)

    # ------------------------------------------------------------------ escrita
    def append(self, flags, key, value):
        """Acrescenta um registro e devolve seu offset."""
        if len(value) > MAX_VALUE_SIZE:
            raise ValueError("valor maior que o limite de 4 GiB")
        offset = self.size
        data = (
            REC_HEADER.pack(REC_MAGIC, flags, key, len(value))
            + value
            + REC_CRC.pack(_crc(flags, key, value))
        )
        self.file.seek(offset)
        self.file.write(data)
        self.size += len(data)
        return offset

    # ------------------------------------------------------------------ leitura
    def read(self, offset):
        """Lê e valida o registro em `offset`. Levanta CorruptionError."""
        if offset < LOG_HEADER.size or offset + REC_OVERHEAD > self.size:
            raise CorruptionError("data.log: offset %d fora do arquivo" % offset)
        self.file.seek(offset)
        raw = self.file.read(REC_HEADER.size)
        if len(raw) != REC_HEADER.size:
            raise CorruptionError("data.log: registro truncado no offset %d" % offset)
        magic, flags, key, length = REC_HEADER.unpack(raw)
        if magic != REC_MAGIC:
            raise CorruptionError("data.log: registro sem assinatura no offset %d" % offset)
        if flags not in (FLAG_VALUE, FLAG_TOMBSTONE):
            raise CorruptionError("data.log: flags inválidas no offset %d" % offset)
        total = REC_OVERHEAD + length
        if offset + total > self.size:
            raise CorruptionError("data.log: registro truncado no offset %d" % offset)
        value = self.file.read(length)
        raw_crc = self.file.read(REC_CRC.size)
        if len(value) != length or len(raw_crc) != REC_CRC.size:
            raise CorruptionError("data.log: registro truncado no offset %d" % offset)
        (crc,) = REC_CRC.unpack(raw_crc)
        if crc != _crc(flags, key, value):
            raise CorruptionError("data.log: CRC inválido no registro do offset %d" % offset)
        return Record(offset, flags, key, value, total)

    def scan(self):
        """Percorre todos os registros do início ao fim (gera Record)."""
        offset = LOG_HEADER.size
        while offset < self.size:
            rec = self.read(offset)
            yield rec
            offset += rec.size

    def truncate(self, size):
        self.file.truncate(size)
        self.size = size

    def sync(self):
        self.file.flush()
        os.fsync(self.file.fileno())

    def close(self):
        if not self.file.closed:
            self.sync()
            self.file.close()
