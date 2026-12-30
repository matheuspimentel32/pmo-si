// Package avtest monta os arquivos dos testes do antivírus. Só para testes.
package avtest

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// EICAR monta o arquivo de teste padrão na hora: o texto inteiro não pode ficar no repositório.
func EICAR() []byte {
	return []byte(strings.Join([]string{`X5O!P%@AP[4\PZX54(P^)7CC)7}$`, "EICAR", "-STANDARD-", "ANTIVIRUS", "-TEST-FILE!", "$H+H*"}, ""))
}

// Zip monta um ZIP com os arquivos dados.
func Zip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, content := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write(content)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// LockedZip marca o arquivo de dentro como protegido por senha.
func LockedZip(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.CreateRaw(&zip.FileHeader{Name: "a.txt", Flags: 1, CompressedSize64: 20, UncompressedSize64: 8, CRC32: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(make([]byte, 20))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
