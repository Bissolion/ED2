"""Storage engine: junta o log de dados e o índice hash em disco."""

import os

from .datalog import FLAG_TOMBSTONE, FLAG_VALUE, DataLog
from .errors import CorruptionError
from .hashindex import HashIndex

LOG_FILE = "data.log"
INDEX_FILE = "index.idx"


class StorageEngine:
    def __init__(self, data_dir):
        self.data_dir = data_dir
        os.makedirs(data_dir, exist_ok=True)
        self.log_path = os.path.join(data_dir, LOG_FILE)
        self.index_path = os.path.join(data_dir, INDEX_FILE)
        self.log = None
        self.index = None

        self.log = DataLog(self.log_path)
        if not os.path.exists(self.index_path):
            self._rebuild_index()
        else:
            self.index = HashIndex(self.index_path)
            # Índice de uma execução que não terminou normalmente, ou que não
            # corresponde ao log atual, é reconstruído a partir do log.
            if not self.index.clean or self.index.log_size != self.log.size:
                self.index.close()
                self._rebuild_index()
        # Marca como "em uso": se o processo morrer, o próximo start reconstrói.
        self.index.write_header(clean=0)
        self.index.sync()

    def _rebuild_index(self):
        """Reconstrói index.idx lendo data.log do início ao fim."""
        tmp = self.index_path + ".rebuild"
        HashIndex._create(tmp, 1024)
        idx = HashIndex(tmp)
        try:
            for rec in self.log.scan():
                if rec.flags == FLAG_VALUE:
                    idx.put(rec.key, rec.offset)
                else:
                    idx.remove(rec.key)
            idx.write_header(clean=0, log_size=self.log.size)
            idx.sync()
        finally:
            idx.close()
        os.replace(idx.path, self.index_path)
        self.index = HashIndex(self.index_path)

    # -------------------------------------------------------------- operações
    def put(self, key, value):
        offset = self.log.append(FLAG_VALUE, key, value)
        self.index.put(key, offset)

    def get(self, key):
        """Devolve os bytes do valor ou None se a chave não existir."""
        offset = self.index.get(key)
        if offset is None:
            return None
        rec = self.log.read(offset)
        if rec.key != key or rec.flags != FLAG_VALUE:
            raise CorruptionError(
                "índice aponta para um registro inválido (chave %d, offset %d)" % (key, offset)
            )
        return rec.value

    def delete(self, key):
        """Remove a chave. Devolve False se ela não existia."""
        if self.index.get(key) is None:
            return False
        self.log.append(FLAG_TOMBSTONE, key, b"")
        self.index.remove(key)
        return True

    def verify(self):
        """Verifica a integridade dos arquivos. Devolve lista de problemas."""
        problems = []
        try:
            self.log._check_header()
        except CorruptionError as exc:
            return [str(exc)]

        # 1) Todo registro do log é válido (magic, tamanho, CRC). Ao mesmo
        #    tempo, monta em um arquivo temporário (em disco, não na RAM) o
        #    índice "correto" deduzido do log, para comparar com o real.
        tmp_path = os.path.join(self.data_dir, "verify.tmp")
        HashIndex._create(tmp_path, 1024)
        expected = HashIndex(tmp_path)
        try:
            try:
                for rec in self.log.scan():
                    if rec.flags == FLAG_VALUE:
                        expected.put(rec.key, rec.offset)
                    else:
                        expected.remove(rec.key)
            except CorruptionError as exc:
                return [str(exc)]
            for _, key, offset in expected.iter_used():
                actual = self.index.get(key)
                if actual is None:
                    problems.append("chave %d existe no log mas não no índice" % key)
                elif actual != offset:
                    problems.append("índice aponta para versão antiga da chave %d" % key)
                if len(problems) >= 10:
                    return problems
            if expected.used != self.index.used:
                problems.append(
                    "índice tem %d chaves, mas o log tem %d chaves ativas"
                    % (self.index.used, expected.used)
                )
        except CorruptionError as exc:
            problems.append(str(exc))
        finally:
            expected.close()
            os.remove(tmp_path)

        # 2) Todo slot ocupado do índice aponta para um registro de valor com a
        #    mesma chave e é alcançável pela sondagem.
        used = 0
        try:
            for slot, key, offset in self.index.iter_used():
                used += 1
                try:
                    rec = self.log.read(offset)
                except CorruptionError as exc:
                    problems.append("slot %d (chave %d): %s" % (slot, key, exc))
                    continue
                if rec.key != key or rec.flags != FLAG_VALUE:
                    problems.append("slot %d aponta para registro de outra chave" % slot)
                elif self.index.get(key) != offset:
                    problems.append("slot %d (chave %d) não é alcançável pelo hash" % (slot, key))
                if len(problems) >= 10:
                    break
        except CorruptionError as exc:
            problems.append(str(exc))

        if not problems:
            # 3) Os contadores do cabeçalho batem com o conteúdo real da tabela.
            try:
                real_used, real_deleted = self.index.count_states()
            except CorruptionError as exc:
                return [str(exc)]
            if real_used != self.index.used:
                problems.append(
                    "index.idx: cabeçalho diz %d chaves, mas há %d slots ocupados"
                    % (self.index.used, real_used)
                )
            if real_deleted != self.index.deleted:
                problems.append(
                    "index.idx: cabeçalho diz %d slots removidos, mas há %d"
                    % (self.index.deleted, real_deleted)
                )
        return problems

    def close(self):
        if self.index is not None and not self.index.file.closed and self.log is not None:
            self.log.sync()
            self.index.write_header(clean=1, log_size=self.log.size)
            self.index.sync()
            self.index.close()
        if self.log is not None:
            self.log.close()
