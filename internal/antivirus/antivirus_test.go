package antivirus

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/antivirus/avtest"
)

const versionReply = "ClamAV 1.5.5/28226/Wed Dec 30 07:25:01 2026"

func TestAddress(t *testing.T) {
	for _, ok := range []string{"/run/clamav/clamd.ctl", "unix:/run/clamav/clamd.ctl", "127.0.0.1:3310", "[::1]:3310"} {
		if _, err := New(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "clamd.ctl", "unix:clamd.ctl", "0.0.0.0:3310", "10.0.0.5:3310", "[::]:3310", "localhost:3310", "clamav.example.com:3310", "127.0.0.1", "127.0.0.1:0", "tcp://127.0.0.1:3310", "/" + strings.Repeat("x", 107)} {
		if _, err := New(bad); err == nil {
			t.Errorf("aceitou %q", bad)
		}
	}
}

func TestInspect(t *testing.T) {
	pdf := []byte("%PDF-1.7 sintético")
	level := func(n int) []byte {
		b := avtest.Zip(t, map[string][]byte{"a.pdf": pdf})
		for range n - 1 {
			b = avtest.Zip(t, map[string][]byte{"dentro.bin": b}) // o nome não importa, e sim o conteúdo
		}
		return b
	}
	many := map[string][]byte{}
	for i := range MaxZipFiles + 1 {
		many[fmt.Sprint(i)] = nil
	}
	broken := avtest.Zip(t, map[string][]byte{"a.txt": []byte("conteúdo que não confere")})
	broken[45] ^= 0xff
	bomb := avtest.Zip(t, map[string][]byte{"zeros": make([]byte, MaxZipBytes+1)})
	if len(bomb) > 1<<20 {
		t.Fatalf("a bomba deveria ser pequena: %d", len(bomb))
	}
	half := make([]byte, MaxZipBytes/2+1)
	for name, c := range map[string]struct {
		content []byte
		want    string
	}{
		"pdf":                          {pdf, ""},
		"zip limpo":                    {level(1), ""},
		"três níveis":                  {level(3), ""},
		"quatro níveis":                {level(4), ReasonLimits},
		"arquivos demais":              {avtest.Zip(t, many), ReasonLimits},
		"bomba":                        {bomb, ReasonLimits},
		"bomba dividida em dois ZIPs":  {avtest.Zip(t, map[string][]byte{"a.zip": avtest.Zip(t, map[string][]byte{"z": half}), "b.zip": avtest.Zip(t, map[string][]byte{"z": half})}), ReasonLimits},
		"senha":                        {avtest.LockedZip(t), ReasonPassword},
		"senha no ZIP de dentro":       {avtest.Zip(t, map[string][]byte{"x.zip": avtest.LockedZip(t)}), ReasonPassword},
		"conteúdo corrompido":          {broken, ReasonInvalid},
		"só o começo de um ZIP":        {[]byte("PK\x03\x04lixo"), ReasonInvalid},
		"começo de ZIP dentro do ZIP":  {avtest.Zip(t, map[string][]byte{"a": []byte("PK\x03\x04lixo")}), ReasonInvalid},
		"arquivos vazios e uma pasta/": {avtest.Zip(t, map[string][]byte{"pasta/": nil, "vazio": nil}), ""},
	} {
		if got, err := inspect(context.Background(), c.content); err != nil || got != c.want {
			t.Errorf("%s: %q %v, esperado %q", name, got, err, c.want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := inspect(ctx, level(1)); !errors.Is(err, context.Canceled) {
		t.Errorf("prazo vencido: %v", err)
	}
}

// fakeClamd responde como o clamd. scan recebe o que chegou no INSTREAM.
func fakeClamd(t *testing.T, version string, scan func([]byte) string) *Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clamd.ctl")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serveClamd(conn, version, scan)
		}
	}()
	c, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func serveClamd(conn net.Conn, version string, scan func([]byte) string) {
	defer conn.Close()
	command := make([]byte, 0, 16)
	for b := make([]byte, 1); ; {
		if _, err := conn.Read(b); err != nil {
			return
		}
		if b[0] == 0 {
			break
		}
		command = append(command, b[0])
	}
	if string(command) == "zVERSION" {
		_, _ = conn.Write([]byte(version))
		return
	}
	var body []byte
	for {
		var n uint32
		if binary.Read(conn, binary.BigEndian, &n) != nil {
			return
		}
		if n == 0 {
			break
		}
		part := make([]byte, n)
		if _, err := io.ReadFull(conn, part); err != nil {
			return
		}
		body = append(body, part...)
	}
	_, _ = conn.Write([]byte(scan(body)))
}

func TestScan(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789"), 20000) // vai em vários pedaços
	for name, c := range map[string]struct {
		version, reply string
		want           Result
		fails          bool
	}{
		"limpo":                    {versionReply, "stream: OK\x00", Result{Status: Clean}, false},
		"infectado":                {versionReply, "stream: Eicar-Test-Signature FOUND\x00", Result{Status: Infected, Threat: "Eicar-Test-Signature"}, false},
		"nome estranho":            {versionReply, "stream: a\nb FOUND\x00", Result{Status: Infected, Threat: "a?b"}, false},
		"senha vista pelo clamd":   {versionReply, "stream: Heuristics.Encrypted.Zip FOUND\x00", Result{Status: Unverifiable, Threat: ReasonPassword}, false},
		"limite visto pelo clamd":  {versionReply, "stream: Heuristics.Limits.Exceeded.MaxFiles FOUND\x00", Result{Status: Unverifiable, Threat: ReasonLimits}, false},
		"erro do clamd":            {versionReply, "INSTREAM size limit exceeded. ERROR\x00", Result{}, true},
		"resposta vazia":           {versionReply, "", Result{}, true},
		"resposta cortada":         {versionReply, "stream: OK", Result{}, true},
		"resposta parecida com OK": {versionReply, "stream: OK mas não FOUND? OK\x00", Result{}, true},
		"sem definições":           {"ClamAV 1.5.5", "stream: OK\x00", Result{}, true},
	} {
		var got []byte
		cl := fakeClamd(t, c.version+"\x00", func(b []byte) string { got = b; return c.reply })
		r, err := cl.Scan(context.Background(), big)
		if c.fails {
			if !errors.Is(err, ErrUnavailable) || r.Status == Clean {
				t.Errorf("%s: %+v %v", name, r, err)
			}
			continue
		}
		c.want.Engine = "ClamAV 1.5.5/28226"
		if err != nil || r != c.want {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		if !bytes.Equal(got, big) {
			t.Errorf("%s: o clamd recebeu %d bytes", name, len(got))
		}
	}
}

func TestUnavailable(t *testing.T) {
	off, err := New(filepath.Join(t.TempDir(), "nada.ctl"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := off.Scan(context.Background(), []byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("desligado: %v", err)
	}
	release := make(chan struct{})
	defer close(release)
	slow := fakeClamd(t, versionReply+"\x00", func([]byte) string { <-release; return "stream: OK\x00" })
	slow.timeout = 200 * time.Millisecond
	start := time.Now()
	if _, err := slow.Scan(context.Background(), []byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("lento: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Error("o prazo não foi respeitado")
	}
}

func TestStatus(t *testing.T) {
	st, err := fakeClamd(t, versionReply+"\x00", nil).Status(context.Background())
	if err != nil || st.Engine != "ClamAV 1.5.5" || st.Definitions != "28226" || !st.Updated.Equal(time.Date(2026, 12, 30, 7, 25, 1, 0, time.Local)) {
		t.Errorf("%+v %v", st, err)
	}
}

// TestRealClamd usa o ClamAV de verdade. Sem PMO_TEST_CLAMAV_ADDR, é pulado.
func TestRealClamd(t *testing.T) {
	addr := os.Getenv("PMO_TEST_CLAMAV_ADDR")
	if addr == "" {
		t.Skip("PMO_TEST_CLAMAV_ADDR não definido")
	}
	c, err := New(addr)
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Log(st, st.Updated)
	pdf := []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF")
	inZip := avtest.Zip(t, map[string][]byte{"eicar.com": avtest.EICAR()})
	for name, tc := range map[string]struct {
		content []byte
		want    string
	}{
		"PDF limpo":           {pdf, Clean},
		"ZIP limpo":           {avtest.Zip(t, map[string][]byte{"a.pdf": pdf, "b.txt": []byte("texto")}), Clean},
		"EICAR sozinho":       {avtest.EICAR(), Infected},
		"EICAR no ZIP":        {inZip, Infected},
		"EICAR no ZIP do ZIP": {avtest.Zip(t, map[string][]byte{"dentro.zip": inZip, "limpo.txt": []byte("texto")}), Infected},
		"ZIP com senha":       {avtest.LockedZip(t), Unverifiable},
	} {
		r, err := c.Scan(context.Background(), tc.content)
		if err != nil || r.Status != tc.want {
			t.Errorf("%s: %+v %v", name, r, err)
		}
		t.Log(name, r)
	}
}
