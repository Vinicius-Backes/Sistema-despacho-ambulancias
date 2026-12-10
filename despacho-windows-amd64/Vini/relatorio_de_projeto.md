# Relatório de projeto — Etapa 1

## 1. Encontrar os chamados próximos de uma ambulância

**Estrutura:** índice espacial dividido em blocos da grade.

**Custo por turno:** a busca consulta os blocos próximos da ambulância, evitando percorrer todos os chamados abertos. O custo depende da quantidade de blocos consultados e dos chamados.

**Alternativa descartada:** percorrer um slice com todos os chamados a cada turno. Essa alternativa é muito cara no cenário de estresse.

## 2. Descartar os chamados expirados

**Estrutura:** heap mínimo próprio, organizado pelo prazo dos chamados.

**Custo por turno:** consultar o menor prazo tem custo O(1). Remover chamados expirados custa O(log n) por remoção, sendo n a quantidade de elementos no heap.

**Alternativa descartada:** percorrer todos os chamados para verificar seus prazos, pois isso exigiria uma varredura completa a cada turno.

## 3. Remover um chamado pelo identificador

**Estrutura:** tabela hash implementada manualmente, associando o identificador do chamado à sua posição ou referência na estrutura.

**Custo por turno:** busca e remoção possuem custo O(1) esperado.

**Alternativa descartada:** procurar o identificador percorrendo todos os chamados, com custo O(n).

## 4. Evitar que duas ambulâncias escolham o mesmo chamado

**Estrutura:** mecanismo de reserva de chamados durante o processamento do turno.

**Custo por turno:** a consulta e a atualização da reserva devem ter custo constante esperado por tentativa.

**Alternativa descartada:** permitir que todas as ambulâncias escolham independentemente, pois isso poderia direcionar várias delas ao mesmo chamado.

## 5. Encontrar o hospital mais próximo

**Estrutura:** vetor de hospitais, percorrido para calcular a distância Manhattan entre a posição da ambulância ou do chamado e cada hospital.

**Custo por turno:** O(H) por consulta, sendo H a quantidade de hospitais. A distância do hospital mais próximo é calculada quando o chamado é inserido e armazenada no nó para reutilização durante a seleção.

**Alternativa descartada:** recalcular a distância até todos os hospitais durante cada avaliação de candidato, repetindo cálculos que poderiam ser armazenados.