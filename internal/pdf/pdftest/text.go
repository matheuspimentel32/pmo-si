// Package pdftest lê o texto de um PDF gerado pelo sistema. Só para testes.
package pdftest

import (
	"bytes"
	"compress/zlib"
	"io"
	"regexp"
	"strings"
	"testing"
	"unicode/utf16"
)

var streams = regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`)

// Text devolve o texto das páginas, na ordem, com um espaço entre os trechos.
func Text(t *testing.T, file []byte) string {
	t.Helper()
	var out strings.Builder
	for _, m := range streams.FindAllSubmatch(file, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			continue
		}
		page, _ := io.ReadAll(r)
		if bytes.Contains(page, []byte("BT ")) {
			readPage(&out, page)
		}
	}
	return out.String()
}

// Squeeze tira os espaços, para comparar textos que o PDF quebrou em várias linhas.
func Squeeze(s string) string { return strings.Join(strings.Fields(s), "") }

// readPage junta o que está entre parênteses, em UTF-16.
func readPage(out *strings.Builder, page []byte) {
	var raw []byte
	inside := false
	for i := 0; i < len(page); i++ {
		c := page[i]
		switch {
		case !inside:
			inside = c == '('
		case c == '\\':
			i++
			if c = page[i]; c == 'r' {
				c = '\r'
			}
			raw = append(raw, c)
		case c == ')':
			inside = false
			u := make([]uint16, len(raw)/2)
			for j := range u {
				u[j] = uint16(raw[2*j])<<8 | uint16(raw[2*j+1])
			}
			out.WriteString(string(utf16.Decode(u)) + " ")
			raw = raw[:0]
		default:
			raw = append(raw, c)
		}
	}
}
