package antivirus

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
)

// Limites do ZIP. Contam o que sai de verdade da descompactação, e não o tamanho que o arquivo declara.
const (
	MaxZipFiles  = 1000
	MaxZipLevels = 3 // o ZIP enviado é o nível 1
	MaxZipBytes  = 100 << 20
)

var (
	errLimits   = errors.New("limites do ZIP")
	errPassword = errors.New("ZIP com senha")
)

const encrypted = 0x1 // bit de senha no cabeçalho de cada arquivo do ZIP

func isZip(b []byte) bool {
	return bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06"))
}

// inspect devolve por que o arquivo não pode ser verificado ("" = pode). Só abre ZIP. O erro é do ctx.
func inspect(ctx context.Context, content []byte) (string, error) {
	if !isZip(content) {
		return "", nil
	}
	b := budget{files: MaxZipFiles, bytes: MaxZipBytes}
	err := b.open(ctx, content, 1)
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err == nil:
		return "", nil
	case errors.Is(err, errPassword):
		return ReasonPassword, nil
	case errors.Is(err, errLimits):
		return ReasonLimits, nil
	}
	return ReasonInvalid, nil // corrompido ou com compactação que não conhecemos
}

// budget é o que ainda pode sair do ZIP, somando todos os níveis.
type budget struct {
	files int
	bytes int64
}

func (b *budget) open(ctx context.Context, content []byte, level int) error {
	if level > MaxZipLevels {
		return errLimits
	}
	z, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return err
	}
	if b.files -= len(z.File); b.files < 0 {
		return errLimits
	}
	for _, f := range z.File {
		if f.Flags&encrypted != 0 {
			return errPassword
		}
	}
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := b.entry(ctx, f, level); err != nil {
			return err
		}
	}
	return nil
}

// entry lê um arquivo do ZIP até o fim, o que também confere o CRC. ZIP dentro do ZIP é aberto.
func (b *budget) entry(ctx context.Context, f *zip.File, level int) error {
	if f.FileInfo().IsDir() && f.UncompressedSize64 == 0 {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	in := &io.LimitedReader{R: r, N: b.bytes + 1}
	head := make([]byte, 4)
	n, err := io.ReadFull(in, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	head = head[:n]
	var inner bytes.Buffer
	var rest io.Writer = io.Discard
	if isZip(head) {
		inner.Write(head)
		rest = &inner
	}
	if _, err := io.Copy(rest, in); err != nil {
		return err
	}
	if b.bytes -= b.bytes + 1 - in.N; b.bytes < 0 {
		return errLimits
	}
	if isZip(head) {
		return b.open(ctx, inner.Bytes(), level+1)
	}
	return nil
}
