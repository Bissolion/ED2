# Workload público de persistência

Execute `persistence-setup.jsonl` em um diretório de dados vazio. Em seguida, sem apagar ou recriar esse diretório, execute `persistence-restart.jsonl` em um novo processo do engine.

Compare cada arquivo de saída com o arquivo `.expected.jsonl` correspondente usando `scripts/check_results.py`.
