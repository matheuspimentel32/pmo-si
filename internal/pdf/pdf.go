// Package pdf monta o documento PDF do dossiê (14.4): texto corrido, com o mesmo rodapé em toda página.
// Todo texto entra como texto: nada do que a pessoa digitou é interpretado.
package pdf

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"time"
	"unicode"

	"codeberg.org/go-pdf/fpdf"
)

//go:embed fonts/DejaVuSans.ttf
var regular []byte

//go:embed fonts/DejaVuSans-Bold.ttf
var bold []byte

// Kind é o papel de um bloco na página.
type Kind int

// Tipos de bloco.
const (
	Section Kind = iota // título de seção
	Item                // subtítulo: uma etapa, uma atividade, um pedido
	Field               // rótulo e valor
	Text                // parágrafo
)

// Block é um pedaço do documento. Label só existe em Field.
type Block struct {
	Kind        Kind
	Label, Text string
}

// Doc é o documento inteiro.
type Doc struct {
	Title   string
	Footer  string                       // quando foi gerado e por quem
	Page    func(page, total int) string // número da página no idioma de quem gera
	Created time.Time
	Blocks  []Block
}

const (
	margin     = 18.0 // mm
	footerSize = 16.0
	font       = "dejavu"
)

// Bytes gera o arquivo. São duas passadas: a primeira só conta as páginas, para o rodapé dizer o total.
func (d Doc) Bytes() ([]byte, error) {
	first := d.build(0)
	if err := first.Error(); err != nil {
		return nil, err
	}
	doc := d.build(first.PageCount())
	var out bytes.Buffer
	if err := doc.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (d Doc) build(total int) *fpdf.Fpdf {
	p := fpdf.New("P", "mm", "A4", "")
	p.AddUTF8FontFromBytes(font, "", bytes.Clone(regular)) // cada documento com a sua cópia: a biblioteca não promete só ler
	p.AddUTF8FontFromBytes(font, "B", bytes.Clone(bold))
	p.SetMargins(margin, margin, margin)
	p.SetAutoPageBreak(true, margin+footerSize/2)
	p.SetTitle(clean(d.Title), true)
	p.SetCreator("PMO SI", true)
	p.SetCreationDate(d.Created)
	p.SetModificationDate(d.Created)
	p.SetFooterFunc(func() {
		p.SetLeftMargin(margin)
		p.SetY(-footerSize)
		p.SetFont(font, "", 7.5)
		p.SetTextColor(90, 90, 90)
		p.MultiCell(0, 3.8, clean(d.Page(p.PageNo(), total)+"\n"+d.Footer), "T", "C", false)
	})
	p.AddPage()
	p.SetFont(font, "B", 16)
	p.MultiCell(0, 7.5, clean(d.Title), "", "L", false)
	for _, b := range d.Blocks {
		write(p, b)
	}
	return p
}

// write escreve um bloco. Título e subtítulo não ficam sozinhos no fim da página.
func write(p *fpdf.Fpdf, b Block) {
	p.SetTextColor(20, 20, 20)
	switch b.Kind {
	case Section:
		p.SetLeftMargin(margin)
		p.Ln(5)
		keep(p, 30)
		p.SetFont(font, "B", 12.5)
		p.MultiCell(0, 7, clean(b.Text), "B", "L", false)
		p.Ln(1.5)
	case Item:
		p.SetLeftMargin(margin)
		p.Ln(2)
		keep(p, 18)
		p.SetFont(font, "B", 9.5)
		p.MultiCell(0, 5, clean(b.Text), "", "L", false)
	case Field:
		p.SetLeftMargin(margin + 4)
		p.SetX(margin + 4)
		p.SetFont(font, "B", 8.5)
		p.Write(4.6, clean(b.Label)+": ")
		p.SetFont(font, "", 8.5)
		p.Write(4.6, clean(b.Text))
		p.Ln(5)
	case Text:
		p.SetLeftMargin(margin + 4)
		p.SetX(margin + 4)
		p.SetFont(font, "", 8.5)
		p.MultiCell(0, 4.6, clean(b.Text), "", "L", false)
		p.Ln(0.6)
	}
}

// keep começa outra página quando sobra menos que space, em mm.
func keep(p *fpdf.Fpdf, space float64) {
	_, height := p.GetPageSize()
	if p.GetY()+space > height-margin-footerSize/2 {
		p.AddPage()
	}
}

// clean deixa só o que a fonte sabe desenhar. O resto aparece pelo código, como [U+1F600]: num documento de
// auditoria, um caractere que some ou que inverte a ordem do texto esconde informação.
func clean(s string) string {
	var out strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case r == '\n':
			out.WriteRune(r)
		case r == '\r':
		case r == '\t' || r == '\u00A0':
			out.WriteByte(' ')
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || !drawable(r):
			fmt.Fprintf(&out, "[U+%04X]", r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
