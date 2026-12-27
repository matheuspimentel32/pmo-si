// Package qr desenha QR codes (ISO/IEC 18004) para o cadastro do aplicativo autenticador (plano F9).
// Só o necessário: modo byte, correção de erro M, versões 1 a 10 (até 213 bytes).
package qr

import (
	"errors"
	"fmt"
	"strings"
)

// ErrTooLong indica texto acima da capacidade da versão 10.
var ErrTooLong = errors.New("qr: texto longo demais")

// version descreve a correção M de cada versão: blocos, bytes de correção por bloco, total de bytes de dados
// e centros dos padrões de alinhamento.
type version struct {
	blocks, ecc, data int
	align             []int
}

var versions = []version{
	{1, 10, 16, nil}, {1, 16, 28, []int{6, 18}}, {1, 26, 44, []int{6, 22}}, {2, 18, 64, []int{6, 26}}, {2, 24, 86, []int{6, 30}},
	{4, 16, 108, []int{6, 34}}, {4, 18, 124, []int{6, 22, 38}}, {4, 22, 154, []int{6, 24, 42}}, {5, 22, 182, []int{6, 26, 46}},
	{5, 26, 216, []int{6, 28, 50}},
}

// Code é a matriz pronta. Dark[linha][coluna].
type Code struct {
	Size int
	Dark [][]bool
}

// grid é a matriz em construção; fixed marca os módulos que não recebem dados nem máscara.
type grid struct {
	Code
	fixed [][]bool
}

// Encode monta o QR code do texto.
func Encode(text string) (Code, error) {
	n := 1
	for ; n <= len(versions); n++ {
		if len(text) <= capacity(n) {
			break
		}
	}
	if n > len(versions) {
		return Code{}, ErrTooLong
	}
	v := versions[n-1]
	g := newGrid(17 + 4*n)
	g.patterns(n, v)
	g.place(interleave(dataBytes(text, n, v), v))
	return g.bestMask(), nil
}

// countBits é o tamanho do campo com o número de bytes do texto.
func countBits(n int) int {
	if n < 10 {
		return 8
	}
	return 16
}

func capacity(n int) int { return (versions[n-1].data*8 - 4 - countBits(n)) / 8 }

// dataBytes escreve modo, tamanho, texto, terminador e preenchimento.
func dataBytes(text string, n int, v version) []byte {
	var bits []bool
	put := func(value, size int) {
		for i := size - 1; i >= 0; i-- {
			bits = append(bits, value>>i&1 == 1)
		}
	}
	put(4, 4) // modo byte
	put(len(text), countBits(n))
	for i := range len(text) {
		put(int(text[i]), 8)
	}
	put(0, min(4, v.data*8-len(bits)))
	for len(bits)%8 != 0 {
		put(0, 1)
	}
	for pad := 0xEC; len(bits) < v.data*8; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	out := make([]byte, v.data)
	for i, b := range bits {
		if b {
			out[i/8] |= 0x80 >> (i % 8)
		}
	}
	return out
}

// interleave separa os dados em blocos, calcula a correção de cada um e intercala tudo.
func interleave(data []byte, v version) []byte {
	short, long := v.data/v.blocks, v.data%v.blocks // os últimos blocos têm um byte a mais
	var blocks, checks [][]byte
	for i := range v.blocks {
		size := short
		if i >= v.blocks-long {
			size++
		}
		blocks, checks = append(blocks, data[:size]), append(checks, remainder(data[:size], v.ecc))
		data = data[size:]
	}
	var out []byte
	for i := range short + 1 {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := range v.ecc {
		for _, c := range checks {
			out = append(out, c[i])
		}
	}
	return out
}

// mul multiplica em GF(2^8) com o polinômio 0x11D.
func mul(a, b byte) byte {
	var p int
	x := int(a)
	for ; b > 0; b >>= 1 {
		if b&1 == 1 {
			p ^= x
		}
		if x <<= 1; x > 0xFF {
			x ^= 0x11D
		}
	}
	return byte(p)
}

// remainder calcula os bytes de correção Reed-Solomon.
func remainder(data []byte, n int) []byte {
	gen := make([]byte, n) // coeficientes sem o de maior grau, que é sempre 1
	gen[n-1] = 1
	root := byte(1)
	for range n {
		for j := range gen {
			gen[j] = mul(gen[j], root)
			if j+1 < n {
				gen[j] ^= gen[j+1]
			}
		}
		root = mul(root, 2)
	}
	out := make([]byte, n)
	for _, d := range data {
		f := d ^ out[0]
		copy(out, out[1:])
		out[n-1] = 0
		for i := range out {
			out[i] ^= mul(gen[i], f)
		}
	}
	return out
}

func newMatrix(size int) [][]bool {
	m := make([][]bool, size)
	for i := range m {
		m[i] = make([]bool, size)
	}
	return m
}

func newGrid(size int) *grid { return &grid{Code{size, newMatrix(size)}, newMatrix(size)} }

func (g *grid) set(row, col int, dark bool) { g.Dark[row][col], g.fixed[row][col] = dark, true }

func abs(v int) int { return max(v, -v) }

// patterns desenha os módulos fixos: sincronismo, cantos, alinhamento, versão e a área do formato.
func (g *grid) patterns(n int, v version) {
	for i := range g.Size {
		g.set(6, i, i%2 == 0)
		g.set(i, 6, i%2 == 0)
	}
	for _, c := range [][2]int{{3, 3}, {3, g.Size - 4}, {g.Size - 4, 3}} {
		for dr := -4; dr <= 4; dr++ {
			for dc := -4; dc <= 4; dc++ {
				if r, k := c[0]+dr, c[1]+dc; r >= 0 && r < g.Size && k >= 0 && k < g.Size {
					ring := max(abs(dr), abs(dc))
					g.set(r, k, ring != 2 && ring != 4)
				}
			}
		}
	}
	last := len(v.align) - 1
	for i, r := range v.align {
		for j, c := range v.align {
			if (i == 0 && j == 0) || (i == 0 && j == last) || (i == last && j == 0) {
				continue // lugar dos cantos
			}
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					g.set(r+dr, c+dc, max(abs(dr), abs(dc)) != 1)
				}
			}
		}
	}
	g.format(0) // reserva o lugar; o valor certo entra com a máscara
	if n >= 7 {
		g.version(n)
	}
}

// bch acrescenta os bits de correção do formato e da versão.
func bch(value, poly, bits int) int {
	r := value << bits
	for i := 17; i >= bits; i-- {
		if r>>i&1 == 1 {
			r ^= poly << (i - bits)
		}
	}
	return value<<bits | r
}

// format escreve as duas cópias do nível de correção (M = 00) e da máscara.
func (g *grid) format(mask int) {
	f := bch(mask, 0x537, 10) ^ 0x5412
	bit := func(i int) bool { return f>>i&1 == 1 }
	for i := range 6 {
		g.set(i, 8, bit(i))
		g.set(8, 5-i, bit(9+i))
	}
	g.set(7, 8, bit(6))
	g.set(8, 8, bit(7))
	g.set(8, 7, bit(8))
	for i := range 8 {
		g.set(8, g.Size-1-i, bit(i))
	}
	for i := 8; i < 15; i++ {
		g.set(g.Size-15+i, 8, bit(i))
	}
	g.set(g.Size-8, 8, true) // módulo sempre escuro
}

func (g *grid) version(n int) {
	v := bch(n, 0x1F25, 12)
	for i := range 18 {
		a, b := g.Size-11+i%3, i/3
		g.set(b, a, v>>i&1 == 1)
		g.set(a, b, v>>i&1 == 1)
	}
}

// place espalha os bits em ziguezague, de baixo para cima e da direita para a esquerda.
func (g *grid) place(data []byte) {
	i := 0
	for right := g.Size - 1; right > 0; right -= 2 {
		if right == 6 {
			right-- // coluna do sincronismo
		}
		up := (right+1)&2 == 0
		for k := range g.Size {
			row := k
			if up {
				row = g.Size - 1 - k
			}
			for _, col := range []int{right, right - 1} {
				if !g.fixed[row][col] && i < len(data)*8 {
					g.Dark[row][col] = data[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

var masks = []func(r, c int) bool{
	func(r, c int) bool { return (r+c)%2 == 0 },
	func(r, _ int) bool { return r%2 == 0 },
	func(_, c int) bool { return c%3 == 0 },
	func(r, c int) bool { return (r+c)%3 == 0 },
	func(r, c int) bool { return (r/2+c/3)%2 == 0 },
	func(r, c int) bool { return r*c%2+r*c%3 == 0 },
	func(r, c int) bool { return (r*c%2+r*c%3)%2 == 0 },
	func(r, c int) bool { return ((r+c)%2+r*c%3)%2 == 0 },
}

// masked devolve uma cópia com a máscara e o formato aplicados.
func (g *grid) masked(mask int) Code {
	out := &grid{Code{g.Size, newMatrix(g.Size)}, newMatrix(g.Size)}
	for r := range g.Size {
		for c := range g.Size {
			out.Dark[r][c] = g.Dark[r][c] != (!g.fixed[r][c] && masks[mask](r, c))
		}
	}
	out.format(mask)
	return out.Code
}

// bestMask escolhe a máscara mais fácil de ler, pela pontuação da norma.
func (g *grid) bestMask() Code {
	best, score := Code{}, -1
	for m := range masks {
		c := g.masked(m)
		if p := c.penalty(); score < 0 || p < score {
			best, score = c, p
		}
	}
	return best
}

func (c Code) penalty() int {
	total, dark := 0, 0
	for i := range c.Size {
		row, col := make([]bool, c.Size), make([]bool, c.Size)
		for j := range c.Size {
			row[j], col[j] = c.Dark[i][j], c.Dark[j][i]
			if c.Dark[i][j] {
				dark++
			}
			if i > 0 && j > 0 && c.Dark[i][j] == c.Dark[i-1][j] && c.Dark[i][j] == c.Dark[i][j-1] && c.Dark[i][j] == c.Dark[i-1][j-1] {
				total += 3
			}
		}
		total += linePenalty(row) + linePenalty(col)
	}
	return total + abs(dark*20-c.Size*c.Size*10)/(c.Size*c.Size)*10
}

// linePenalty pontua sequências longas da mesma cor e desenhos parecidos com os cantos.
func linePenalty(line []bool) int {
	total, run := 0, 0
	var s strings.Builder
	for i, d := range line {
		if i > 0 && d == line[i-1] {
			run++
		} else {
			run = 1
		}
		if run == 5 {
			total += 3
		} else if run > 5 {
			total++
		}
		if d {
			s.WriteByte('1')
		} else {
			s.WriteByte('0')
		}
	}
	for i := 0; i+11 <= s.Len(); i++ {
		if p := s.String()[i : i+11]; p == "10111010000" || p == "00001011101" {
			total += 40
		}
	}
	return total
}

// Quiet é a margem clara obrigatória em volta do desenho, em módulos.
const Quiet = 4

// Side é o lado do desenho com a margem, para o viewBox do SVG.
func (c Code) Side() int { return c.Size + 2*Quiet }

// Path desenha os módulos escuros como um caminho SVG, já com a margem.
func (c Code) Path() string {
	var b strings.Builder
	for r, line := range c.Dark {
		for k := 0; k < c.Size; k++ {
			start := k
			for k < c.Size && line[k] {
				k++
			}
			if k > start {
				fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", start+Quiet, r+Quiet, k-start, k-start)
			}
		}
	}
	return b.String()
}
