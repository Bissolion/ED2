# ED2 · Armazenamento chave-valor em disco

[Repositório do projeto no GitHub](https://github.com/Bissolion/ED2)

## Integrantes

- Luiz Felipe Bissoli
- Miguel Ribeiro
- Gustavo Rodrigues

## Experimento rápido: feche o programa e consulte a mesma chave

Na raiz do projeto, em Linux, use Bash e `python3` no PATH. A versão mínima é Python 3.8 e a versão testada foi 3.13. A biblioteca padrão atende a todas as dependências do programa. A execução dispensa compilação. Em Debian ou Ubuntu, instale o interpretador com `sudo apt install python3`, se necessário.

```bash
chmod +x run.sh tests/run_tests.sh   # se a extração removeu a permissão
ensaio=$(mktemp -d)
printf '%s\n' '{"id":1,"op":"put","key":17,"value":{"cidade":"Belém"}}' > "$ensaio/gravar.jsonl"
printf '%s\n' '{"id":2,"op":"get","key":17}' > "$ensaio/ler.jsonl"
./run.sh --data-dir "$ensaio/base" --input "$ensaio/gravar.jsonl" --output "$ensaio/escrita.jsonl"
./run.sh --data-dir "$ensaio/base" --input "$ensaio/ler.jsonl" --output "$ensaio/leitura.jsonl"
cat "$ensaio/leitura.jsonl"
```

A última linha deve trazer o identificador 2, o status `ok` e o objeto gravado pelo primeiro processo. O programa cria a pasta indicada em `--data-dir` na primeira abertura. Reutilizar o caminho permite continuar trabalhando com aquela base.

## O que pode entrar em um arquivo JSONL?

Cada linha carrega um pedido com seu próprio `id`. As respostas seguem a sequência de entrada, uma por linha, com o identificador correspondente. As chaves são inteiros de 0 a 2⁶⁴ − 1. O campo `value` aceita qualquer valor JSON.

| Pedido | Campos além de `id` e `op` | Efeito e resposta |
|---|---|---|
| `put` | `key`, `value` | Grava ou substitui o valor. Retorna `ok`. |
| `get` | `key` | Devolve `ok` com `value` ou `not_found`. |
| `delete` | `key` | Retorna `ok` ao remover e `not_found` se a chave estiver ausente. Uma chave removida pode ser inserida novamente. |
| `verify` | nenhum | Retorna `ok` se log e índice passarem nas verificações de integridade. |

Uma linha malformada, uma operação desconhecida, a falta de um campo obrigatório ou uma chave fora do intervalo gera `status: "error"` com a descrição em `message`. O processamento prossegue na linha seguinte. Se a abertura dos arquivos da base falhar, o programa escreve o diagnóstico em stderr, gera uma resposta de erro por pedido e termina com código 1.

## Como reproduzir a validação

Para rodar toda a suíte, execute `bash tests/run_tests.sh`. Ela compara o workload público com o gabarito da disciplina, mede tempo e espaço nas duas fases da carga do grupo e executa os testes unitários. O gerador `tests/gen_workloads.py` trabalha com 5.002 chaves e cerca de 20 mil operações por fase. Para rodar só os unitários, use `python3 -m unittest discover -s tests -v`.

Para conferir apenas o teste público, execute o bloco abaixo na raiz. Cada volta inicia outro processo. A pasta de dados é compartilhada e cada comparação deve produzir `PASS`.

```bash
ensaio=$(mktemp -d)
for fase in persistence-setup persistence-restart; do
  ./run.sh --data-dir "$ensaio/base" --input "workloads/public/$fase.jsonl" --output "$ensaio/$fase.out"
  python3 scripts/check_results.py "workloads/public/$fase.expected.jsonl" "$ensaio/$fase.out"
done
```

## Onde uma chave fica guardada?

`src/main.py` conecta a linha de comando aos arquivos JSONL. Em `src/ase/`, o módulo `protocol.py` interpreta os campos e monta a resposta. O módulo `engine.py` coordena as operações, a abertura e o fechamento da base.

**Histórico dos valores.** O módulo `datalog.py` acrescenta ao fim de `data.log` um registro para cada gravação ou remoção efetiva. O cabeçalho de 16 bytes contém a assinatura `ASELOG01`, a versão e um campo reservado. Os inteiros usam little-endian. Cada registro contém, em ordem:

| Bytes | Conteúdo |
|---:|---|
| 4 | Assinatura de registro `0xA5E1D00D` |
| 1 | Tipo: 0 para valor, 1 para remoção |
| 8 | Chave |
| 4 | Comprimento do conteúdo em bytes |
| variável | Valor JSON codificado em UTF-8 |
| 4 | CRC32 calculado do tipo até o último byte do conteúdo |

**Localização da versão atual.** O módulo `hashindex.py` mantém a tabela em `index.idx`. Seus primeiros 48 bytes guardam `ASEIDX01`, versão, indicador de fechamento limpo, capacidade, contadores de posições ocupadas e removidas e tamanho registrado do log. Cada posição usa 17 bytes: um para o estado (livre, ocupado ou removido), oito para a chave e oito para o deslocamento no log.

O finalizador splitmix64 escolhe a posição inicial. Colisões levam à sondagem das posições seguintes. Uma atualização muda o deslocamento associado à chave. Uma consulta segue esse deslocamento e verifica assinatura, chave e CRC. Uma remoção deixa uma marca tanto no histórico quanto na tabela. As operações acessam em disco as posições visitadas, o que permite trabalhar com bases maiores que a RAM.

A tabela começa com 1.024 posições. Quando posições ocupadas e removidas somam mais de 70% da capacidade, o índice é refeito em outro arquivo e instalado com `os.replace`. Ele dobra se as posições ocupadas somarem mais de 35% da capacidade total. Caso contrário, conserva o tamanho e elimina as marcas de remoção.

## Reabertura, integridade e limites

Ao fechar normalmente, o programa sincroniza o log, registra seu tamanho e a marca `clean = 1` no cabeçalho do índice e sincroniza o índice com `fsync`. Na abertura, um índice ausente, marcado como em uso ou com tamanho de log divergente pode ser refeito pela leitura do histórico. Durante o uso, a marca fica em zero.

`verify` percorre o histórico, valida as assinaturas, os limites dos registros e os CRCs e constrói uma tabela temporária em disco. Confere as chaves e os deslocamentos contra a tabela em uso e confronta os contadores do cabeçalho com os estados das posições.

Use um processo por diretório. O log cresce mesmo quando a chave é sobrescrita ou removida, pois a implementação conserva versões antigas. Uma leitura traz o valor inteiro para a memória, e o campo de comprimento comporta até 4 GiB menos um byte. Um registro interrompido pode ser detectado, mas exige intervenção para reparo. As gravações nos dois arquivos também não formam uma transação: se o log receber o registro e a escrita do índice falhar, a operação retorna erro e seu efeito pode aparecer após a reconstrução.

