# Central de Despacho: bot de ambulâncias (Go)

Trabalho de Estruturas de Dados (UFPR): um bot em Go que controla uma equipe de ambulâncias numa grade. A cada turno o servidor envia os chamados novos, os chamados recolhidos e o estado das ambulâncias, e o bot responde com um movimento (`N`, `S`, `L`, `O` ou `P`) por ambulância. Pontua-se quando uma ambulância recolhe um chamado e o entrega em qualquer hospital.

- **Etapa 1:** grade aberta, distâncias de Manhattan.
- **Etapa 2:** mapa com quarteirões bloqueados, então as distâncias são calculadas sobre o grafo das células livres.

O bot que entrego está em [`Vini/`](Vini/main.go) e implementa a **Etapa 2**.

## Estruturas de dados

Todas implementadas à mão, sem o tipo `map`, sem `container/*` e sem bibliotecas de terceiros, conforme as restrições do trabalho.

| Problema | Estrutura | Custo |
|---|---|---|
| Quais chamados estão numa célula? | Lista encadeada por célula, com ligações anterior e próximo nos nós | O(1) para consultar e remover um nó |
| Achar um chamado só pelo ID | Tabela hash com endereçamento aberto e sondagem linear | O(1) esperado |
| Próximo chamado a expirar | Heap mínimo ordenado pelo prazo | O(log n) |
| Distância real de qualquer célula ao hospital mais próximo | Vetor calculado por BFS multifonte a partir dos hospitais, uma vez no preparo | O(1) por consulta |
| Melhor chamado alcançável e caminho até ele | BFS por ambulância, com orçamento de busca e de tempo por turno | limitado pelo orçamento |
| Alocação de nós sem pressão no coletor de lixo | Pool de nós com lista de livres | O(1) |

O relatório de projeto (decisões e alternativas descartadas) está em [`Vini/relatorio_de_projeto.md`](Vini/relatorio_de_projeto.md).

## Estrutura do repositório

```
Vini/                bot desenvolvido (main.go, go.mod, relatório)
ingenuo/             bot de referência do professor (ponto de partida)
servidor-fonte/      código-fonte do servidor do jogo (kit do professor)
visualizador/        index.html para ver replays no navegador
LEIAME.md            instruções originais do kit
```

Os executáveis do kit (`bin/`) não ficam no repositório. Baixe o kit completo no material da disciplina: https://tads-ufpr-alexkutzke.github.io/ds143-material/trabalho_2026_02/

## Como rodar

Requisitos: Go 1.22 ou mais recente e o kit do professor (`bin/` com `servidor`, `corretor` e os bots de referência).

Compile o bot (no Windows, PowerShell):

```
cd Vini
go build -o meubot.exe .
```

Rode uma partida da Etapa 2 contra um bot de referência e grave o replay:

```
..\bin\servidor.exe -cenario medio -etapa 2 -semente 1 -replay partida.jsonl .\meubot.exe ..\bin\etapa2.exe
```

Rode a correção em várias sementes:

```
..\bin\corretor.exe -etapa 2 -bin ..\bin -sementes 1-10 .
```

No Linux e no macOS, os comandos são os mesmos, com `/` nos caminhos e sem `.exe`. Os cenários são `pequeno`, `medio` e `estresse`. Para assistir ao replay, abra `visualizador/index.html` no navegador e escolha o arquivo `partida.jsonl`.

A medida de tempo usada na correção (tempo de processador) só existe no Linux. Em Windows e macOS o servidor mede tempo de relógio, então a margem do teste de tempo fica menos precisa. Para medir como a correção mede, use Linux, WSL2 ou Docker (veja o `LEIAME.md`).

## Autor

Vinicius Backes Gonçalves, UFPR.
