package pdf

import (
	"encoding/binary"
	"sort"
	"sync"
)

// span é um intervalo de caracteres que a fonte desenha.
type span struct{ first, last uint32 }

// covered lê uma vez quais caracteres existem nas duas fontes embutidas.
var covered = sync.OnceValue(func() [2][]span { return [2][]span{spans(regular), spans(bold)} })

// drawable diz se as duas fontes têm o caractere. A biblioteca de PDF não aceita os que passam de U+FFFF.
func drawable(r rune) bool {
	if r > 0xFFFF {
		return false
	}
	for _, list := range covered() {
		i := sort.Search(len(list), func(i int) bool { return list[i].last >= uint32(r) })
		if i == len(list) || list[i].first > uint32(r) {
			return false
		}
	}
	return true
}

// spans lê a tabela cmap (formato 12, Unicode completo) de um arquivo TrueType. O arquivo faz parte do
// programa, então não há entrada externa; o teste confere que a leitura funciona.
func spans(ttf []byte) []span {
	u16, u32 := binary.BigEndian.Uint16, binary.BigEndian.Uint32
	var cmap []byte
	for i := 0; i < int(u16(ttf[4:])); i++ {
		if t := ttf[12+16*i:]; string(t[:4]) == "cmap" {
			cmap = ttf[u32(t[8:]):]
		}
	}
	for i := 0; i < int(u16(cmap[2:])); i++ {
		sub := cmap[u32(cmap[8+8*i:]):]
		if u16(sub) != 12 {
			continue
		}
		out := make([]span, u32(sub[12:]))
		for g := range out {
			out[g] = span{u32(sub[16+12*g:]), u32(sub[20+12*g:])}
		}
		return out
	}
	return nil
}
