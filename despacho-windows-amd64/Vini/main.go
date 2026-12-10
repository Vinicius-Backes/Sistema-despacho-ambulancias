// Bot de despacho de ambulâncias — Etapa 2 (mapa com quarteirões bloqueados).
//
// # VISÃO GERAL
//
// A cada turno o servidor manda os chamados novos, os chamados recolhidos e o
// estado das nossas ambulâncias; o bot responde com um movimento (N/S/L/O/P)
// por ambulância. Pontuamos quando uma ambulância recolhe um chamado e o
// entrega em QUALQUER hospital.
//
// Com bloqueios, a distância de Manhattan subestima o caminho real, então todo
// cálculo de distância passa a ser feito sobre o grafo das células livres
// (cada célula é um vértice, vizinhas N/S/L/O são ligadas por aresta de peso 1).
//
// ESTRUTURAS DE DADOS (e o problema que cada uma resolve)
//
//   - Lista encadeada por célula (cabecas + Anterior/Proximo nos nós):
//     "quais chamados estão nesta célula?" em O(1), e remoção de um nó em O(1).
//   - Tabela hash própria (endereçamento aberto, sondagem linear):
//     "dado só o ID, onde está o chamado?" em O(1) esperado. Necessária porque
//     o servidor avisa a recolha apenas pelo ID, que não serve de índice.
//   - Heap mínimo por prazo:
//     "qual o próximo chamado a expirar?" em O(log n), sem varrer todos. O
//     servidor não avisa expiração, então o bot descobre sozinho pelo prazo.
//   - Vetor dh (BFS multifonte a partir dos hospitais, feita UMA vez no preparo):
//     "qual a distância real de qualquer célula ao hospital mais próximo?" em
//     O(1). Também serve de bússola para a ambulância ocupada voltar ao hospital.
//   - BFS por ambulância (planejar):
//     "qual o melhor chamado alcançável e qual o caminho até ele?".
//   - Pool de nós com lista de livres (nos + livres):
//     evita alocar por chamado; reaproveita posições liberadas.
//
// RESTRIÇÕES DO TRABALHO RESPEITADAS: sem tipo map, sem container/*, sem
// bibliotecas de terceiros; leitura e escrita com buffer.
package main

import (
	"bufio"
	"bytes"
	"os"
	"runtime/debug"
	"strconv"
	"time"
)

const (
	// --- Orçamento da busca (BFS) -------------------------------------------
	// candXxx  = quantos chamados a BFS examina antes de desistir de procurar
	//            mais (limite "suave"; o limite "duro" é 3x este valor).
	// celXxx   = quantas células a BFS pode enfileirar no máximo.
	// "Normal" é usado no modo caminho guardado (muitas ambulâncias),
	// "Reduz" quando o turno já gastou tempo demais.
	candNormal, celNormal = 256, 40_000
	candReduz, celReduz   = 48, 4_000

	// Tempo (ms de relógio desde o início do turno) em que passamos a usar o
	// orçamento reduzido e em que paramos de planejar de vez. Parar de planejar
	// só deixa ambulâncias sem plano esperando; estourar os 100 ms do teto
	// paralisaria a equipe inteira, então esperar é bem melhor.
	msReduzir, msParar = 15, 45

	// Com poucas ambulâncias (cenários pequeno e médio) a BFS a cada turno é
	// barata e rende mais pontos (reage a chamados novos/graves e ao que a outra
	// equipe recolhe). Com muitas (estresse) ela estoura o p99 de tempo, então
	// guardamos o caminho e só replanejamos quando necessário.
	maxAmbReplanejar      = 30
	candReplan, celReplan = 384, 60_000

	// --- Capacidades fixas, alocadas uma vez no preparo ---------------------
	// Fixar evita append que dobra a capacidade (copia dezenas de MB num turno
	// só, o que destruiria o p99). O pico no estresse é ~500 mil chamados abertos.
	capNos  = 1_000_000
	capHash = 1 << 21 // potência de 2: o módulo vira "& (tam-1)"

	// Marca uma célula bloqueada no vetor vis. Como vis[c] >= carimbo é "já
	// visitada", usar o maior int32 faz a célula bloqueada parecer sempre
	// visitada, e a BFS testa bloqueio e visita com UMA comparação só.
	bloqueado = int32(1<<31 - 1)
)

// Chamado é o que o servidor envia: id, posição, valor e prazo (último turno
// em que ainda pode ser recolhido).
type Chamado struct {
	ID, X, Y, Valor, Prazo int
}

// Ambulancia é o estado de uma ambulância nossa no turno atual.
type Ambulancia struct {
	ID, X, Y int
	Livre    bool
}

type Hospital struct{ X, Y int }

// No é um chamado dentro do índice. Além dos dados do chamado guarda:
//   - DistHospital: distância real dele ao hospital mais próximo (lida de dh
//     uma única vez, na inserção);
//   - Anterior/Proximo: ligações da lista encadeada da célula (índices em
//     nos[], -1 = fim), o que permite remover em O(1) sem varrer a lista;
//   - Celula: célula onde está (para atualizar cabecas ao remover a cabeça);
//   - Reservado: true enquanto alguma ambulância NOSSA o persegue, para duas
//     ambulâncias da equipe não irem ao mesmo chamado.
type No struct {
	Chamado
	DistHospital      int
	Anterior, Proximo int32
	Celula            int32
	Reservado         bool
}

// Expiracao é uma entrada do heap de prazos. Guarda o ID (e não o índice do
// nó) porque o nó pode já ter sido removido/reaproveitado; a validade é
// conferida pela tabela hash na hora de expirar (remoção preguiçosa).
type Expiracao struct{ Prazo, ID int }

// Indice reúne todas as estruturas de dados do bot.
type Indice struct {
	largura, altura int

	// W é a largura da grade COM moldura: largura+2. A grade interna é cercada
	// por uma borda de células bloqueadas, assim os vizinhos c-W, c+W, c+1, c-1
	// de qualquer célula livre existem sempre, e a BFS não precisa testar se
	// saiu do mapa. A célula (x,y) do jogo fica no índice (y+1)*W + (x+1).
	W int32

	cabecas []int32 // cabecas[célula] = primeiro nó da lista de chamados da célula (-1 = vazia)
	nos     []No    // pool de nós
	usados  int     // quantas posições do pool já foram alguma vez usadas
	livres  []int32 // pilha de posições do pool liberadas, prontas para reuso
	tabela  []int32 // hash ID -> nó. 0 = vazio, -1 = removido (lápide), v>0 = índice do nó + 1
	heap    []Expiracao

	// --- grafo ---
	dh   []int32 // dh[célula] = distância real ao hospital mais próximo (-2 = bloqueada)
	vis  []int32 // carimbo da última BFS que visitou a célula; bloqueada = "bloqueado"
	mov  []byte  // mov[célula] = índice (0..3) do movimento usado para ENTRAR na célula na BFS atual
	fila []int32 // fila da BFS (reutilizada; cada célula entra no máximo uma vez por BFS)

	// carim é um contador que identifica cada BFS. Em vez de zerar milhões de
	// posições de vis a cada busca (caro), cada BFS usa um carimbo novo: a
	// célula conta como visitada se vis[c] >= carimbo.
	carim int32

	limCand, limCel int // orçamento da BFS no turno/ambulância atual
	turno           int // turno atual (usado para checar prazos)
}

var (
	leitor    *bufio.Scanner
	escritor  *bufio.Writer
	hospitais []Hospital
	indice    Indice
	bufNum    [16]int // buffer reutilizado por numeros(): evita alocar a cada linha
	bufSaida  []byte  // buffer reutilizado para montar a resposta do turno
	planos    []Plano // planos[idDaAmbulancia]

	// Movimentos, na MESMA ordem dos deslocamentos off = {-W, +W, +1, -1}
	// usados nas BFS: Norte (y-1), Sul (y+1), Leste (x+1), Oeste (x-1).
	dirs = [4]byte{'N', 'S', 'L', 'O'}
)

// Plano guarda o alvo e o caminho já calculado de uma ambulância. Como os
// bloqueios são fixos durante a partida, o caminho continua válido até o fim:
// basta seguir os passos, sem refazer a BFS.
type Plano struct {
	Ativo   bool   // há um alvo reservado e um caminho em andamento?
	AlvoID  int    // ID do chamado perseguido
	Caminho []byte // passos restantes + já dados, na ordem ('N','S','L','O')
	Pos     int    // próximo passo a executar
}

// ============================================================================
// ENTRADA
// ============================================================================

// linha lê a próxima linha da entrada. O slice devolvido só vale até a
// próxima leitura (o Scanner reaproveita o buffer interno).
func linha() ([]byte, bool) {
	if !leitor.Scan() {
		return nil, false
	}
	return leitor.Bytes(), true
}

// numeros extrai os inteiros não negativos de uma linha, ignorando palavras
// ("TURNO 3" -> [3]; "0 20 30 LIVRE" -> [0 20 30]). Não aloca: escreve em
// bufNum, então o resultado também só vale até a próxima chamada. É bem mais
// barato que strings.Fields + Atoi com ~1000 linhas por turno no estresse.
func numeros(l []byte) []int {
	n, i := 0, 0
	for i < len(l) {
		if l[i] >= '0' && l[i] <= '9' {
			v := 0
			for i < len(l) && l[i] >= '0' && l[i] <= '9' {
				v = v*10 + int(l[i]-'0')
				i++
			}
			if n < len(bufNum) {
				bufNum[n] = v
				n++
			}
		} else {
			i++
		}
	}
	return bufNum[:n]
}

// prox lê a próxima linha e devolve seus inteiros (nil no fim da entrada).
func prox() []int {
	l, ok := linha()
	if !ok {
		return nil
	}
	return numeros(l)
}

// ============================================================================
// TABELA HASH DE IDs  (ID do chamado -> posição do nó em nos[])
//
// Endereçamento aberto com sondagem linear, escrita à mão porque o tipo map é
// proibido. Valores da tabela: 0 = nunca usada, -1 = lápide (item removido),
// v > 0 = nó (v-1). Lápides mantêm a sondagem de outras chaves funcionando.
// ============================================================================

// hashID embaralha os bits do ID (finalizador do SplitMix64). Os IDs são
// aleatórios e sem ordem, mas misturar bem evita agrupamentos ruins.
func hashID(id int) uint64 {
	x := uint64(id)
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// posicao procura o ID. Se achar, devolve (posição na tabela, true). Se não,
// devolve (primeira posição vazia da sondagem, false). Termina porque a
// tabela (2M) tem bem mais posições que chamados vivos (<= ~500 mil).
func (in *Indice) posicao(id int) (int, bool) {
	mask := len(in.tabela) - 1  // máscara para módulo (potência de 2)
	p := int(hashID(id)) & mask // posição inicial da sondagem
	for {                       // loop infinito: a tabela tem espaço de sobra, então sempre termina
		v := in.tabela[p] // 0 = vazia, -1 = lápide, >0 = nó+1
		if v == 0 {
			return p, false
		}
		if v > 0 && in.nos[v-1].ID == id {
			return p, true
		}
		p = (p + 1) & mask // próxima posição na sondagem
	}
}

// buscar devolve o índice do nó com esse ID, ou -1 se não existe (nunca
// existiu, já foi recolhido ou já expirou).
func (in *Indice) buscar(id int) int32 {
	p, ok := in.posicao(id)
	if !ok {
		return -1
	}
	return in.tabela[p] - 1
}

// inserirHash grava o nó na tabela, reaproveitando a primeira lápide
// encontrada na sondagem (assim a tabela não se enche de lápides à toa).
func (in *Indice) inserirHash(id int, no int32) {
	mask := len(in.tabela) - 1  //máscara para módulo (potência de 2)
	p := int(hashID(id)) & mask // posição inicial da sondagem
	primeiroRemovido := -1      // primeira lápide encontrada na sondagem, ou -1 se não achou
	for {
		v := in.tabela[p] // 0 = vazia, -1 = lápide, >0 = nó+1
		if v == 0 {
			if primeiroRemovido >= 0 { // reaproveita lápide em vez de ocupar posição nova
				p = primeiroRemovido // marca a posição da primeira lápide
			}
			in.tabela[p] = no + 1 // grava o nó (v>0 = nó+1)
			return
		}
		if v == -1 && primeiroRemovido < 0 { // marca a primeira lápide encontrada
			primeiroRemovido = p // marca a posição da primeira lápide
		}
		p = (p + 1) & mask // próxima posição na sondagem
	}
}

// removerHash marca a posição do ID como lápide (-1).
func (in *Indice) removerHash(id int) {
	p, ok := in.posicao(id) // acha a posição do ID (ou a primeira vazia, se não existe)
	if ok {
		in.tabela[p] = -1
	}
}

// ============================================================================
// HEAP MÍNIMO DE EXPIRAÇÃO (ordenado por prazo)
//
// O topo é sempre o chamado de menor prazo. A cada turno expirar() retira do
// topo tudo com prazo < turno, em vez de varrer todos os chamados. A remoção é
// "preguiçosa": se o chamado já saiu (recolhido), a entrada do heap fica até
// chegar ao topo, e aí buscar() devolve -1 e ela é simplesmente ignorada.
// ============================================================================

// subirHeap restaura a ordem do heap subindo o elemento i (após inserção).
func (in *Indice) subirHeap(i int) {
	for i > 0 {
		pai := (i - 1) / 2                          // pai de i no heap binário
		if in.heap[pai].Prazo <= in.heap[i].Prazo { // se já está em ordem, acabou
			break
		}
		in.heap[pai], in.heap[i] = in.heap[i], in.heap[pai] // troca com o pai
		i = pai                                             // sobe para a posição do pai e repete o teste
	}
}

// descerHeap restaura a ordem descendo o elemento i (após retirar o topo).
func (in *Indice) descerHeap(i int) {
	for {
		e := i*2 + 1 // filho esquerdo de i no heap binário
		if e >= len(in.heap) {
			return
		}
		d := e + 1
		if d < len(in.heap) && in.heap[d].Prazo < in.heap[e].Prazo {
			e = d // escolhe o filho de menor prazo
		}
		if in.heap[i].Prazo <= in.heap[e].Prazo {
			return
		}
		in.heap[i], in.heap[e] = in.heap[e], in.heap[i]
		i = e
	}
}

func (in *Indice) empilharExpiracao(e Expiracao) {
	in.heap = append(in.heap, e) // capacidade reservada no preparo: não realoca
	in.subirHeap(len(in.heap) - 1)
}

// topoExpiracao retira e devolve o chamado de menor prazo do heap. Se o heap
func (in *Indice) topoExpiracao() Expiracao {
	r := in.heap[0]       // o topo do heap é o de menor prazo
	n := len(in.heap) - 1 // novo tamanho do heap após a remoção
	in.heap[0] = in.heap[n]
	in.heap = in.heap[:n]
	if n > 0 {
		in.descerHeap(0)
	}
	return r
}

// ============================================================================
// CHAMADOS (inserção, remoção, expiração)
// ============================================================================

// celula converte (x,y) do jogo para o índice na grade com moldura.
func (in *Indice) celula(x, y int) int32 { return int32(y+1)*in.W + int32(x+1) }

// adicionar insere um chamado novo: pega uma posição do pool, coloca o nó na
// cabeça da lista da sua célula, registra o ID na hash e o prazo no heap.
// Custo: O(1) + O(log n) do heap.
func (in *Indice) adicionar(c Chamado) {
	var ni int32            // posição do nó no pool (nos[])
	if len(in.livres) > 0 { // reaproveita posição liberada
		ni = in.livres[len(in.livres)-1]         // pega a última posição livre
		in.livres = in.livres[:len(in.livres)-1] // remove da pilha de livres
	} else {
		ni = int32(in.usados) // pega a próxima posição do pool
		in.usados++
	}
	cel := in.celula(c.X, c.Y) // célula do chamado
	n := &in.nos[ni]
	n.Chamado = c
	n.DistHospital = int(in.dh[cel]) // distância real até o hospital, já pré-calculada
	n.Celula = cel
	n.Reservado = false
	// insere na cabeça da lista duplamente encadeada da célula
	n.Anterior = -1
	n.Proximo = in.cabecas[cel]
	if n.Proximo >= 0 {
		in.nos[n.Proximo].Anterior = ni
	}
	in.cabecas[cel] = ni
	in.inserirHash(c.ID, ni)
	in.empilharExpiracao(Expiracao{c.Prazo, c.ID})
}

// removerNo tira o nó da lista da célula (O(1) graças ao Anterior/Proximo),
// da hash, e devolve a posição ao pool de livres.
func (in *Indice) removerNo(ni int32) {
	n := &in.nos[ni]
	if n.Anterior >= 0 {
		in.nos[n.Anterior].Proximo = n.Proximo
	} else {
		in.cabecas[n.Celula] = n.Proximo // era a cabeça da lista
	}
	if n.Proximo >= 0 {
		in.nos[n.Proximo].Anterior = n.Anterior
	}
	in.removerHash(n.ID)
	n.Proximo = -1
	n.Anterior = -1
	in.livres = append(in.livres, ni)
}

// removerID remove um chamado conhecido só pelo ID (aviso de "recolhido").
func (in *Indice) removerID(id int) {
	if ni := in.buscar(id); ni >= 0 {
		in.removerNo(ni)
	}
}

// expirar descarta todos os chamados cujo prazo já passou, olhando só o topo
// do heap. Custo proporcional ao número de expirados, não ao total de abertos.
func (in *Indice) expirar(turno int) {
	for len(in.heap) > 0 && in.heap[0].Prazo < turno { // prazo < turno = expirado
		e := in.topoExpiracao()             // e recebe o chamado de menor prazo
		if ni := in.buscar(e.ID); ni >= 0 { // checa se ainda existe (pode ter sido recolhido)
			in.removerNo(ni)
		}
	}
}

// ============================================================================
// BUSCA EM GRAFO
// ============================================================================

// planejar escolhe o melhor chamado para uma ambulância livre em (x,y) e
// devolve o índice dele em nos[] (ou -1) junto com o caminho completo até lá.
//
// Faz uma BFS a partir da ambulância pelas células livres. A BFS visita as
// células em camadas: todas as de distância d, depois as de d+1, etc., então
// "d" é exatamente a distância real (com bloqueios) até a célula visitada. Em
// cada célula visitada olha-se a lista de chamados dela.
//
// Critério de escolha: maximizar valor / (ida + volta), onde ida = d e volta =
// distância real do chamado ao hospital mais próximo (DistHospital). É o
// "valor por turno de viagem". Empates: menor viagem, depois menor distância,
// depois menor ID (resultado determinístico).
//
// Só entram chamados que dá para alcançar a tempo: a ambulância que se move
// agora chega no turno (turno + d - 1), e o prazo é "último turno válido".
//
// Critério de parada (poda): qualquer chamado ainda não visto está a distância
// >= d e vale no máximo 100, logo sua razão é <= 100/d. Se o melhor atual já
// tem razão >= 100/d, nenhum outro pode superá-lo e a busca termina.
// Há também limites de segurança (candidatos examinados e células) para
// limitar o custo no pior caso.
//
// O caminho é reconstruído de trás para frente a partir dos movimentos de
// entrada guardados em mov[] (sem vetor de "pai" separado).
func (in *Indice) planejar(x, y int, caminho []byte) (int32, []byte) {
	in.carim++                    // novo carimbo: invalida visitas de BFS anteriores sem zerar o vetor
	st := in.carim                // carimbo da BFS atual
	W := in.W                     // w é
	off := [4]int32{-W, W, 1, -1} // N, S, L, O (mesma ordem de dirs)
	vis, fila, mov := in.vis, in.fila, in.mov

	s := in.celula(x, y) //
	vis[s] = st
	fila[0] = s
	ini, fim := 0, 1 // fila[ini:fim] = células pendentes

	melhor, melhorCel := int32(-1), s
	melhorValor, melhorViagem, melhorDist := 0, 1, 0
	examinados := 0
	d := 0 // distância da camada que está sendo processada

	for ini < fim {
		// Poda: nada que ainda não vimos (distância >= d) pode superar o melhor.
		if melhor >= 0 && melhorValor*d >= 100*melhorViagem { // razão do melhor >= 100/d
			break
		}
		fimCamada := fim // fila[ini:fimCamada] é exatamente a camada d
		for ; ini < fimCamada; ini++ {
			c := fila[ini]

			// 1) olha os chamados desta célula
			for ni := in.cabecas[c]; ni >= 0; ni = in.nos[ni].Proximo {
				examinados++
				n := &in.nos[ni]
				// pula reservados por outra ambulância nossa e os que não dá
				// para alcançar antes do prazo (d > prazo - turno + 1)
				if n.Reservado || d > n.Prazo-in.turno+1 {
					continue
				}
				viagem := d + n.DistHospital
				if viagem < 1 {
					viagem = 1 // evita divisão por zero
				}
				// compara valor/viagem sem usar divisão (produto cruzado, inteiro)
				melhorar := melhor < 0 || n.Valor*melhorViagem > melhorValor*viagem
				if !melhorar && melhor >= 0 && n.Valor*melhorViagem == melhorValor*viagem {
					// empate de razão: desempata (viagem, distância, ID)
					melhorar = viagem < melhorViagem || (viagem == melhorViagem && (d < melhorDist || (d == melhorDist && n.ID < in.nos[melhor].ID)))
				}
				if melhorar {
					melhor, melhorValor, melhorViagem, melhorDist, melhorCel = ni, n.Valor, viagem, d, c
				}
			}

			// 2) enfileira os vizinhos ainda não visitados. Bloqueadas e a
			// moldura têm vis = "bloqueado" (>= qualquer carimbo), então este
			// único teste já as exclui. mov[nb] guarda por qual movimento
			// entramos em nb, para reconstruir o caminho depois.
			for k := 0; k < 4; k++ {
				nb := c + off[k]
				if vis[nb] < st {
					vis[nb] = st
					mov[nb] = byte(k)
					fila[fim] = nb
					fim++
				}
			}
		}
		// Limites de custo: já temos candidato e examinamos o "suficiente", ou
		// examinamos demais (mesmo sem candidato), ou a BFS ficou grande demais.
		if (melhor >= 0 && examinados >= in.limCand) ||
			examinados >= 3*in.limCand || fim > in.limCel {
			break
		}
		d++
	}

	caminho = caminho[:0] // reaproveita a memória do slice do plano anterior
	if melhor < 0 {
		return -1, caminho
	}
	// Reconstrução: parte da célula do chamado e volta até a ambulância,
	// desfazendo cada movimento de entrada (c -= off[k]). Sai invertido...
	for c := melhorCel; c != s; {
		k := mov[c]
		caminho = append(caminho, dirs[k])
		c -= off[k]
	}
	// ...então inverte para ficar na ordem de execução (ambulância -> chamado).
	for i, j := 0, len(caminho)-1; i < j; i, j = i+1, j-1 {
		caminho[i], caminho[j] = caminho[j], caminho[i]
	}
	return melhor, caminho
}

// passoHospital devolve o movimento de uma ambulância OCUPADA rumo ao hospital
// mais próximo. Como dh[c] é a distância real ao hospital mais próximo, basta
// ir para um vizinho com distância uma unidade menor ("descer o gradiente").
// Custo O(1) por ambulância, sem BFS no turno. Bloqueadas valem -2 e a
// distância procurada (d-1) é >= 0, então nunca são escolhidas.
func (in *Indice) passoHospital(x, y int) byte {
	c := in.celula(x, y)
	d := in.dh[c]
	if d <= 0 { // já está no hospital (ou fora do alcance): fica parada
		return 'P'
	}
	W := in.W
	switch {
	case in.dh[c-W] == d-1:
		return 'N'
	case in.dh[c+W] == d-1:
		return 'S'
	case in.dh[c+1] == d-1:
		return 'L'
	case in.dh[c-1] == d-1:
		return 'O'
	}
	return 'P'
}

// ============================================================================
// PREPARO (tempo limite: 2 s) — lê a mensagem de início e pré-processa
// ============================================================================

func lerInicio() {
	// INICIO largura altura turnos limite_turno_ms limite_preparo_ms equipe num_equipes
	c := prox()
	largura, altura := c[0], c[1]

	// HOSPITAIS h, seguido de h linhas "x y"
	h := prox()[0]
	hospitais = make([]Hospital, h)
	for i := 0; i < h; i++ {
		c = prox()
		hospitais[i] = Hospital{c[0], c[1]}
	}

	// AMBULANCIAS k: não precisamos guardar; o estado completo vem a cada turno.
	k := prox()[0]
	for i := 0; i < k; i++ {
		prox()
	}

	// Aloca TUDO agora, uma vez, com tamanho fixo. W e H incluem a moldura.
	W := int32(largura + 2)
	H := int32(altura + 2)
	total := int(W) * int(H)
	indice = Indice{
		largura: largura, altura: altura, W: W,
		cabecas: make([]int32, total),
		nos:     make([]No, capNos),
		livres:  make([]int32, 0, capNos),
		tabela:  make([]int32, capHash),
		heap:    make([]Expiracao, 0, 1_500_000),
		dh:      make([]int32, total),
		vis:     make([]int32, total),
		mov:     make([]byte, total),
		fila:    make([]int32, total),
	}
	in := &indice
	for i := range in.cabecas {
		in.cabecas[i] = -1 // lista vazia
		in.dh[i] = -1      // -1 = ainda não alcançada pela BFS dos hospitais
	}

	// Moldura bloqueada: marca as quatro bordas da grade ampliada. Assim a BFS
	// nunca precisa verificar limites do mapa.
	marcar := func(cel int32) {
		in.vis[cel] = bloqueado
		in.dh[cel] = -2
	}
	for x := int32(0); x < W; x++ {
		marcar(x)           // linha de cima
		marcar((H-1)*W + x) // linha de baixo
	}
	for y := int32(0); y < H; y++ {
		marcar(y * W)       // coluna da esquerda
		marcar(y*W + W - 1) // coluna da direita
	}

	// BLOQUEIOS b, seguido de b retângulos "x1 y1 x2 y2" (cantos incluídos).
	// Cada célula bloqueada é marcada individualmente; o total é limitado pelo
	// tamanho do mapa.
	b := prox()[0]
	for i := 0; i < b; i++ {
		r := prox()
		x1, y1, x2, y2 := r[0], r[1], r[2], r[3]
		for y := y1; y <= y2; y++ {
			for x := x1; x <= x2; x++ {
				marcar(in.celula(x, y))
			}
		}
	}
	prox() // linha FIM

	// BFS MULTIFONTE a partir de todos os hospitais ao mesmo tempo (todos entram
	// na fila com distância 0). Ao terminar, dh[c] é a distância real de c ao
	// hospital MAIS PRÓXIMO. Custo O(células), pago uma vez. Células bloqueadas
	// (-2) nunca são tocadas, pois só visitamos as que valem -1.
	ini, fim := 0, 0
	for _, hp := range hospitais {
		cel := in.celula(hp.X, hp.Y)
		if in.dh[cel] == -1 {
			in.dh[cel] = 0
			in.fila[fim] = cel
			fim++
		}
	}
	off := [4]int32{-W, W, 1, -1}
	for ini < fim {
		c := in.fila[ini]
		ini++
		d := in.dh[c] + 1
		for k := 0; k < 4; k++ {
			nb := c + off[k]
			if in.dh[nb] == -1 {
				in.dh[nb] = d
				in.fila[fim] = nb
				fim++
			}
		}
	}
}

// ============================================================================
// TURNO
// ============================================================================

// jogarTurno decide e envia o movimento de cada ambulância.
//
//   - Ocupada: desce o gradiente de dh até o hospital (O(1)).
//   - Livre: segue o plano (alvo + caminho). Planeja de novo só se não tem
//     plano, se o alvo sumiu, ou se o caminho acabou sem recolher.
//   - Modo replanejar (poucas ambulâncias): descarta TODOS os planos no início
//     do turno e refaz a BFS de cada livre, reagindo ao estado mais recente.
func jogarTurno(turno int, ambulancias []Ambulancia, inicio time.Time) {
	indice.turno = turno
	replanejar := len(ambulancias) <= maxAmbReplanejar
	if replanejar {
		// Libera todas as reservas ANTES de planejar, senão a primeira
		// ambulância enxergaria os alvos antigos das outras como ocupados e o
		// resultado dependeria da ordem delas. Depois, cada uma reserva o seu
		// novo alvo, e a reserva só vale neste turno.
		for _, a := range ambulancias {
			if a.ID < len(planos) && a.Livre && planos[a.ID].Ativo {
				if ni := indice.buscar(planos[a.ID].AlvoID); ni >= 0 {
					indice.nos[ni].Reservado = false
				}
				planos[a.ID].Ativo = false
			}
		}
	}

	out := bufSaida[:0] // resposta montada num buffer reaproveitado
	for _, a := range ambulancias {
		for a.ID >= len(planos) { // cresce só nos primeiros turnos (ids de 0 a k-1)
			planos = append(planos, Plano{})
		}
		p := &planos[a.ID]
		mov := byte('P') // padrão: ficar parada

		if !a.Livre {
			// Ocupada: leva o paciente ao hospital. Qualquer plano de busca
			// anterior acabou (o chamado foi recolhido).
			p.Ativo = false
			mov = indice.passoHospital(a.X, a.Y)
		} else {
			// Livre. Se tinha plano, confere se ainda vale.
			if p.Ativo {
				ni := indice.buscar(p.AlvoID)
				if ni < 0 || p.Pos >= len(p.Caminho) {
					// ni < 0: alvo recolhido por outra equipe (ou expirou).
					// Pos >= len: chegou ao fim do caminho e continua livre,
					// ou seja, perdeu o sorteio da célula; tenta de novo.
					if ni >= 0 {
						indice.nos[ni].Reservado = false // devolve o chamado ao "mercado"
					}
					p.Ativo = false
				}
			}

			// Sem plano: planeja (BFS), respeitando o orçamento de tempo.
			if !p.Ativo {
				ms := int(time.Since(inicio) / time.Millisecond)
				if ms < msParar { // passou disso, espera: estourar o teto custaria o turno todo
					if ms < msReduzir && replanejar {
						indice.limCand, indice.limCel = candReplan, celReplan
					} else if ms < msReduzir {
						indice.limCand, indice.limCel = candNormal, celNormal
					} else {
						indice.limCand, indice.limCel = candReduz, celReduz
					}
					ni, cam := indice.planejar(a.X, a.Y, p.Caminho)
					p.Caminho, p.Pos = cam, 0
					if ni >= 0 {
						p.Ativo = true
						p.AlvoID = indice.nos[ni].ID
						indice.nos[ni].Reservado = true // as outras ambulâncias nossas não o escolhem
					}
				}
			}

			// Executa o próximo passo do plano. Se o caminho tem tamanho 0
			// (chamado na própria célula), fica parada; recolhe ao fim do turno.
			if p.Ativo && p.Pos < len(p.Caminho) {
				mov = p.Caminho[p.Pos]
				p.Pos++
			}
		}

		// monta "id movimento\n" sem alocar
		out = strconv.AppendInt(out, int64(a.ID), 10)
		out = append(out, ' ', mov, '\n')
	}
	out = append(out, "FIM\n"...)
	bufSaida = out
	escritor.Write(out)
	escritor.Flush() // o servidor espera a resposta: precisa sair já
}

// ============================================================================
// PROGRAMA PRINCIPAL
// ============================================================================

func main() {
	leitor = bufio.NewScanner(os.Stdin)
	leitor.Buffer(make([]byte, 1<<16), 1<<20) // linhas curtas; buffer folgado
	escritor = bufio.NewWriterSize(os.Stdout, 1<<16)

	lerInicio()

	// Desliga o coletor de lixo só depois do preparo (que aloca ~250 MB fixos).
	// Durante a partida quase nada é alocado, e o GC consumiria CPU que conta
	// no tempo de cada turno (o bot roda com GOMAXPROCS=1).
	debug.SetGCPercent(-1)

	escritor.WriteString("PRONTO\n")
	escritor.Flush()

	var ambulancias []Ambulancia // reaproveitado a cada turno
	for {
		l, ok := linha()
		if !ok {
			return // servidor fechou a entrada: fim da partida
		}
		c := numeros(l)
		if len(c) == 0 {
			continue // linha em branco/sem número: ignora
		}
		// O servidor mede o CPU a partir do FIM da mensagem dele; marcamos o
		// início aqui, na primeira linha do turno, como aproximação.
		inicio := time.Now()
		turno := c[0] // "TURNO t"

		// CHAMADOS n: só os novos deste turno ("id x y valor prazo")
		n := prox()[0]
		for i := 0; i < n; i++ {
			c = prox()
			indice.adicionar(Chamado{c[0], c[1], c[2], c[3], c[4]})
		}

		// RECOLHIDOS r: ids recolhidos no turno anterior, por qualquer equipe
		r := prox()[0]
		for i := 0; i < r; i++ {
			indice.removerID(prox()[0])
		}

		// O servidor não avisa expiração: descobrimos pelo prazo (heap).
		indice.expirar(turno)

		// AMBULANCIAS k: "id x y LIVRE|OCUPADA". Pegamos os números e testamos
		// a palavra para saber o estado.
		k := prox()[0]
		ambulancias = ambulancias[:0]
		for i := 0; i < k; i++ {
			l, _ = linha()
			c = numeros(l)
			ambulancias = append(ambulancias, Ambulancia{c[0], c[1], c[2], bytes.Contains(l, []byte("LIVRE"))})
		}

		// PLACAR e: não usamos
		e := prox()[0]
		for i := 0; i < e; i++ {
			prox()
		}
		prox() // linha FIM

		jogarTurno(turno, ambulancias, inicio)
	}
}
