package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"pmo-si/internal/pdf/pdftest"
)

func sample(blocks ...Block) Doc {
	return Doc{Title: "Projeto <b>Ação</b>", Footer: "Gerado em 30/12/2026 10:00 por Ana Prado", Created: time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC),
		Page: func(n, total int) string { return fmt.Sprintf("Página %d de %d", n, total) }, Blocks: blocks}
}

func TestDocument(t *testing.T) {
	var blocks []Block
	for i := range 60 {
		blocks = append(blocks, Block{Section, "", fmt.Sprintf("Seção %d", i)}, Block{Item, "", "Etapa → concluída"},
			Block{Field, "Descrição", "<script>alert('oi')</script> (parêntese) \\ barra {nb}\nsegunda linha: ção ÇÃO ü € “aspas”"},
			Block{Text, "", strings.Repeat("palavra comprida ", 60)})
	}
	file, err := sample(blocks...).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(file, []byte("%PDF-")) {
		t.Fatal("não é PDF")
	}
	text := pdftest.Text(t, file)
	for _, want := range []string{"Projeto <b>Ação</b>", "Seção 59", "Etapa → concluída", "<script>alert('oi')</script> (parêntese) \\ barra {nb}", "segunda linha: ção ÇÃO ü € “aspas”"} {
		if !strings.Contains(text, want) {
			t.Errorf("faltou %q", want)
		}
	}
	pages := strings.Count(text, "Gerado em 30/12/2026 10:00 por Ana Prado")
	if pages < 10 {
		t.Fatalf("só %d páginas com rodapé", pages)
	}
	for n := 1; n <= pages; n++ {
		if !strings.Contains(text, fmt.Sprintf("Página %d de %d ", n, pages)) {
			t.Errorf("rodapé da página %d de %d", n, pages)
		}
	}
}

// Texto hostil não derruba a geração nem some do documento.
func TestHostileText(t *testing.T) {
	huge := strings.Repeat("x", 6000)
	file, err := sample(Block{Item, "", huge}, Block{Field, huge[:300], huge}, Block{Text, "", huge},
		Block{Field, "", ""}, Block{Text, "", ""}, Block{Text, "", "a\u202Egpj.exe \U0001F600 漢 \x00\x07 \xff fim\r\n\tok"}).Bytes()
	if err != nil {
		t.Fatal(err)
	}
	text := pdftest.Text(t, file)
	if n := strings.Count(text, "x"); n != 3*6000+300+1 { // mais o de "exe"
		t.Errorf("texto longo cortado: %d letras", n)
	}
	for _, want := range []string{"[U+202E]", "[U+1F600]", "[U+6F22]", "[U+0000][U+0007]", "\uFFFD fim", "ok"} {
		if !strings.Contains(text, want) {
			t.Errorf("faltou %q", want)
		}
	}
}

func TestDrawable(t *testing.T) {
	for _, r := range "aZ0çãÕ→€–“•·—" {
		if !drawable(r) {
			t.Errorf("%q deveria existir na fonte", r)
		}
	}
	for _, r := range "漢\U0001F600" {
		if drawable(r) {
			t.Errorf("%q não existe na fonte", r)
		}
	}
}

// Duas pessoas geram ao mesmo tempo: as fontes embutidas são compartilhadas e não podem mudar.
func TestParallel(t *testing.T) {
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := sample(Block{Text, "", "ação"}).Bytes(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}
