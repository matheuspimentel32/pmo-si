package qr

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Desenhos de referência, um por versão, no limite de capacidade. Cada um foi lido por um leitor independente
// (gozxing, porte do ZXing, fora do projeto) em 2026-12-27, junto com 639 textos aleatórios de 1 a 213 bytes.
var golden = []struct {
	length, size int
	sum          string
}{
	{14, 21, "07607cf049341e44c55d201da5d07905155dc3803295503c23da06d269d06bd7"},
	{26, 25, "48f2d66f02eaa20ac4678abfa70d4e565353bdf57d5cf2e4a19f953345432abe"},
	{42, 29, "b8a53bf7b1b8084648d628c177e94cbb2fedd8118752fe9a60fe8852f5ca6771"},
	{62, 33, "7b50da932dd7d1b01c5f5a91ae4fb5fee0d50f2eaed260b8abaf30f2c48fac3c"},
	{84, 37, "023fcd40daecbd64a9fdbf9fe898f9aa1b4ed6a7ee7551f1c92a8dc443f4d6e6"},
	{106, 41, "e61b97c7e647a9e04272a5229f8ddb0ac39b44aadafb94b77ca43aa919feac12"},
	{122, 45, "18f21add590f5d689d31e29a8a411d83605ab607fa1decda91536093389c8110"},
	{152, 49, "65023ddbe9dae5fc6447980dd6b997716bb67d10937478d90b45cb24d5a94b97"},
	{180, 53, "5aa13d180ae684f372139c36f084157dc3c2b17e0828cf6a0c38cb2299437fc8"},
	{213, 57, "d29496e5b43d43b811194da37c45a7e320334dd3733f59b66c61ba51b87f2113"},
}

func TestGolden(t *testing.T) {
	for _, g := range golden {
		c, err := Encode(strings.Repeat("Ab1:", 60)[:g.length])
		if err != nil || c.Size != g.size {
			t.Fatalf("%d bytes: lado %d, %v", g.length, c.Size, err)
		}
		if sum := fmt.Sprintf("%x", sha256.Sum256([]byte(c.Path()))); sum != g.sum {
			t.Errorf("%d bytes: o desenho mudou; confira de novo com um leitor independente", g.length)
		}
	}
}

func TestLimits(t *testing.T) {
	if _, err := Encode(strings.Repeat("a", 214)); !errors.Is(err, ErrTooLong) {
		t.Errorf("texto longo: %v", err)
	}
	if c, err := Encode(strings.Repeat("a", 15)); err != nil || c.Size != 25 {
		t.Errorf("deveria passar para a versão 2: lado %d, %v", c.Size, err)
	}
	if c, err := Encode(""); err != nil || c.Side() != 21+2*Quiet {
		t.Errorf("vazio: %v", err)
	}
}
