# Persistent Storage Engine — Estrutura de Dados II

Mecanismo de armazenamento chave-valor persistente. As chaves são `uint64` e os valores têm tamanho variável. Os dados ficam em dois arquivos próprios: um log de dados append-only e um índice hash em disco.

## Integrantes

| Nome | Matrícula |
|---|---|
| Luiz Felipe Bissoli | 20230018086 |
| Miguel Ribeiro | 20230004142 |
| Gustavo Rodrigues | 20230000107 |

## Linguagem, versões e pré-requisitos

| Item | Versão |
|---|---|
| Linguagem | Python 3 (testado com Python 3.13) |
| Versão mínima | Python **3.8** |
| Dependências | nenhuma: só a biblioteca padrão, sem `pip install` e sem compilação |
| Ambiente | Linux com `bash` e o comando `python3` no `PATH` |

Instalação no Ubuntu/Debian, se necessário: `sudo apt install python3`.

## Executar o engine

```bash
chmod +x run.sh tests/run_tests.sh   # se o zip perder as permissões
./run.sh --data-dir CAMINHO_DADOS --input ENTRADA.jsonl --output SAIDA.jsonl
```

O diretório de dados é criado se não existir. Para testar a persistência, rode vários processos com o mesmo `--data-dir`.

Exemplo com o workload público:

```bash
rm -rf /tmp/dados
./run.sh --data-dir /tmp/dados --input workloads/public/persistence-setup.jsonl   --output /tmp/setup.out.jsonl
./run.sh --data-dir /tmp/dados --input workloads/public/persistence-restart.jsonl --output /tmp/restart.out.jsonl
python3 scripts/check_results.py workloads/public/persistence-setup.expected.jsonl   /tmp/setup.out.jsonl
python3 scripts/check_results.py workloads/public/persistence-restart.expected.jsonl /tmp/restart.out.jsonl
```

## Executar os testes

```bash
tests/run_tests.sh
```

O script executa três coisas:
1. o workload público, com o verificador da disciplina;
2. dois workloads grandes do grupo, gerados por `tests/gen_workloads.py` (5.002 chaves e cerca de 20 mil operações por fase, com reinício entre as fases), com tempo e tamanho em disco;
3. os testes unitários em `tests/test_engine.py`, que também podem rodar sozinhos com `python3 -m unittest discover -s tests -v`.

## Protocolo

Entrada e saída em JSONL, uma resposta por linha, na mesma ordem da entrada.

| Operação | Resposta |
|---|---|
| `{"id":1,"op":"put","key":K,"value":V}` | `{"id":1,"status":"ok"}` |
| `{"id":2,"op":"get","key":K}` | `{"id":2,"status":"ok","value":V}` ou `{"id":2,"status":"not_found"}` |
| `{"id":3,"op":"delete","key":K}` | `{"id":3,"status":"ok"}` ou `{"id":3,"status":"not_found"}` se a chave não existir |
| `{"id":4,"op":"verify"}` | `{"id":4,"status":"ok"}` ou erro com a descrição do problema |

Uma requisição inválida (sem `id`, chave fora de `uint64`, campo ausente, operação desconhecida, linha que não é JSON) gera `{"id":…,"status":"error","message":"…"}`. O engine continua processando as linhas seguintes. Se os arquivos de dados estiverem ilegíveis, o engine escreve o motivo no stderr, responde erro para cada operação e termina com código 1.

## Arquitetura

```
src/main.py           leitura/escrita JSONL e argumentos
src/ase/protocol.py   validação das requisições e montagem das respostas
src/ase/engine.py     PUT/GET/DELETE/VERIFY, abertura e fechamento
src/ase/datalog.py    arquivo de dados append-only (data.log)
src/ase/hashindex.py  tabela hash em disco (index.idx)
```

### `data.log`: log append-only

Cabeçalho de 16 bytes (`"ASELOG01"`, versão, reservado), seguido de registros:

| Campo | Tamanho | Descrição |
|---|---|---|
| magic | 4 B | `0xA5E1D00D` |
| flags | 1 B | 0 = valor, 1 = remoção (tombstone) |
| key | 8 B | chave `uint64` |
| length | 4 B | tamanho do valor |
| value | N B | valor (texto JSON em UTF-8) |
| crc32 | 4 B | CRC32 de flags + key + length + value |

Todo PUT e todo DELETE acrescentam um registro no fim do arquivo. Nada é reescrito.

### `index.idx`: tabela hash em disco

Cabeçalho de 48 bytes (`"ASEIDX01"`, versão, flag *clean*, nº de slots, ocupados, removidos, tamanho do log) seguido de slots de 17 bytes `[estado 1B][key 8B][offset 8B]`.

- O hash é o finalizador *splitmix64*, com endereçamento aberto e sondagem linear.
- Cada operação lê e escreve só os slots que visita (`seek` + `read`/`write`). Nem o índice nem os dados precisam caber na RAM.
- Quando ocupados + removidos passam de 70% dos slots, o índice é reconstruído em um arquivo novo, que depois substitui o antigo com `os.replace`. O arquivo novo tem o dobro de slots se mais da metade da carga for de slots ocupados; se a carga for quase toda de slots removidos, ele mantém o mesmo tamanho e só limpa as marcas de remoção.

### Operações

- **PUT**: acrescenta um registro ao log e grava o offset no slot da chave. Uma sobrescrita só troca o offset do slot.
- **GET**: encontra o slot, lê o registro no offset e confere magic, CRC e chave.
- **DELETE**: grava um tombstone no log e marca o slot como removido. Reinserir é um PUT normal.
- **VERIFY**: lê o log inteiro validando cada registro (magic, limites, CRC) e monta, em um arquivo temporário em disco, o índice que deveria existir. Em seguida compara esse índice com `index.idx` e confere se os contadores de ocupados e removidos do cabeçalho batem com a tabela.

### Persistência

Ao terminar normalmente, o engine faz `fsync` dos dois arquivos e grava `clean = 1` no índice. Ao abrir, se o índice não existir, estiver com `clean = 0` ou não corresponder ao tamanho do log, ele é reconstruído a partir do log, que é a fonte da verdade.

## Limitações

- **Sem compactação**: valores sobrescritos e removidos continuam ocupando espaço no log.
- **Sem recuperação após crash** (não é requisito). Se o índice estiver desatualizado, ele é reconstruído, mas um registro parcialmente gravado no fim do log é detectado pelo VERIFY e não é reparado.
- **Sem concorrência**: um processo por diretório de dados.
- **Um valor é lido inteiro para a memória** em cada GET. O limite é 4 GiB por valor.
- **Sem transações**: se a escrita no índice falhar depois de o registro já ter sido acrescentado ao log, a operação responde erro, mas o registro continua no log e reaparece se o índice for reconstruído. É uma situação excepcional (falha de E/S) e recuperação após falhas não é requisito.

## Estrutura do repositório

```
run.sh                  contrato de execução da disciplina
src/                    código-fonte do engine
tests/                  testes do grupo (unitários, workloads grandes, script do zip)
scripts/check_results.py  verificador fornecido pela disciplina
workloads/public/       workload público de persistência
docs/report.html        fonte do relatório
report.pdf              relatório (2 a 4 páginas)
```

## Relatório

O `report.pdf` é gerado a partir de `docs/report.html`: abra o HTML no navegador e use *Imprimir → Salvar como PDF* (A4, sem cabeçalho e rodapé).

## Empacotamento para a entrega

```bash
tests/make_zip.sh MLG   # gera ED2_2026_2_grupo-MLG.zip
```

O script monta o zip a partir do último commit, com `README.md`, `run.sh`, `src/`, `tests/` e `report.pdf` na raiz, e roda o workload público dentro do zip extraído para conferir que ele funciona.
