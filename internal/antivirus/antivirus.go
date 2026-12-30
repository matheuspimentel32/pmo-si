// Package antivirus verifica arquivos pelo clamd, o serviço do ClamAV (14.5). Só a biblioteca padrão.
//
// Regra: sem resposta clara do clamd não há resultado. Quem chama recusa o arquivo.
package antivirus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Resultados de uma verificação, iguais aos do banco (migração 0026).
const (
	Clean        = "clean"
	Infected     = "infected"
	Unverifiable = "unverifiable" // o conteúdo não pode ser verificado por inteiro
)

// Motivos de Unverifiable.
const (
	ReasonPassword = "password"
	ReasonLimits   = "limits"
	ReasonInvalid  = "invalid"
)

// ErrUnavailable: o antivírus está fora do ar, demorou demais ou respondeu algo inesperado.
var ErrUnavailable = errors.New("antivirus: verificação indisponível")

const (
	scanTime   = 30 * time.Second // do início da verificação até a resposta
	statusTime = 5 * time.Second
	maxReply   = 4 << 10
	chunk      = 64 << 10
	maxSocket  = 107
	parallel   = 2 // verificações ao mesmo tempo: um ZIP aberto pode ocupar 100 MB de memória
)

// Result é o resultado de um arquivo. Threat é a ameaça, ou o motivo quando não é verificável.
type Result struct {
	Status string
	Threat string
	Engine string // versão do ClamAV e das definições
}

// Status é a situação do serviço.
type Status struct {
	Engine      string // ex.: ClamAV 1.5.5
	Definitions string // número das definições
	Updated     time.Time
}

func (s Status) String() string { return s.Engine + "/" + s.Definitions }

// Client conversa com um clamd deste computador.
type Client struct {
	network, addr string
	timeout       time.Duration
	slots         chan struct{}
}

// New lê o endereço. Só vale socket local ou endereço de loopback: o protocolo do clamd não tem senha nem
// criptografia, então não pode passar pela rede.
func New(addr string) (*Client, error) {
	c := &Client{network: "unix", addr: strings.TrimPrefix(addr, "unix:"), timeout: scanTime, slots: make(chan struct{}, parallel)}
	if filepath.IsAbs(c.addr) {
		if len(c.addr) > maxSocket {
			return nil, errors.New("PMO_CLAMAV_ADDR inválido: o caminho do socket passa de 107 caracteres, o limite do Linux")
		}
		return c, nil
	}
	ap, err := netip.ParseAddrPort(addr)
	if err != nil || !ap.Addr().IsLoopback() || ap.Port() == 0 {
		return nil, errors.New("PMO_CLAMAV_ADDR inválido: use o socket local (/run/clamav/clamd.ctl) ou um endereço deste computador (127.0.0.1:3310)")
	}
	c.network, c.addr = "tcp", ap.String()
	return c, nil
}

// Status pergunta a versão. Sem definições carregadas, o serviço conta como indisponível.
func (c *Client) Status(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, statusTime)
	defer cancel()
	reply, err := c.ask(ctx, "VERSION", nil)
	if err != nil {
		return Status{}, err
	}
	return parseVersion(reply)
}

func parseVersion(reply string) (Status, error) {
	parts := strings.SplitN(reply, "/", 3)
	if len(parts) != 3 || !strings.HasPrefix(parts[0], "ClamAV ") || parts[1] == "" || len(reply) > 150 || strings.ContainsFunc(reply, unicode.IsControl) {
		return Status{}, fmt.Errorf("%w: versão sem definições", ErrUnavailable)
	}
	at, err := time.ParseInLocation(time.ANSIC, parts[2], time.Local)
	if err != nil {
		return Status{}, fmt.Errorf("%w: data das definições", ErrUnavailable)
	}
	return Status{Engine: parts[0], Definitions: parts[1], Updated: at}, nil
}

// Scan verifica um arquivo. O ZIP é aberto antes, para recusar o que o clamd deixaria passar em silêncio:
// senha, compactação desconhecida e conteúdo acima dos limites.
func (c *Client) Scan(ctx context.Context, content []byte) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return Result{}, fmt.Errorf("%w: fila cheia", ErrUnavailable)
	}
	st, err := c.Status(ctx)
	if err != nil {
		return Result{}, err
	}
	reason, err := inspect(ctx, content)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if reason != "" {
		return Result{Unverifiable, reason, st.String()}, nil
	}
	reply, err := c.ask(ctx, "INSTREAM", content)
	if err != nil {
		return Result{}, err
	}
	r, err := parseScan(reply)
	r.Engine = st.String()
	return r, err
}

func parseScan(reply string) (Result, error) {
	if reply == "stream: OK" {
		return Result{Status: Clean}, nil
	}
	threat, found := strings.CutSuffix(reply, " FOUND")
	threat, ok := strings.CutPrefix(threat, "stream: ")
	if !found || !ok || threat == "" {
		return Result{}, fmt.Errorf("%w: resposta inesperada", ErrUnavailable)
	}
	switch { // avisos do clamd sobre o que ele não conseguiu abrir, não ameaças
	case strings.HasPrefix(threat, "Heuristics.Encrypted."):
		return Result{Status: Unverifiable, Threat: ReasonPassword}, nil
	case strings.HasPrefix(threat, "Heuristics.Limits.Exceeded"):
		return Result{Status: Unverifiable, Threat: ReasonLimits}, nil
	}
	return Result{Status: Infected, Threat: cleanName(threat)}, nil
}

// cleanName limita o nome da ameaça, que vai para a trilha e para o banco.
func cleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == unicode.ReplacementChar {
			return '?'
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// ask manda um comando e lê a resposta. body vai em pedaços, com o tamanho antes de cada um (INSTREAM).
func (c *Client) ask(ctx context.Context, command string, body []byte) (string, error) {
	fail := func(err error) (string, error) { return "", fmt.Errorf("%w: %w", ErrUnavailable, err) }
	conn, err := (&net.Dialer{}).DialContext(ctx, c.network, c.addr)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) }) // prazo ou desistência
	defer stop()
	w := bufio.NewWriterSize(conn, chunk+4)
	_, _ = w.WriteString("z" + command + "\x00")
	if command == "INSTREAM" {
		for len(body) > 0 {
			n := min(len(body), chunk)
			_ = binary.Write(w, binary.BigEndian, uint32(n))
			_, _ = w.Write(body[:n])
			body = body[n:]
		}
		_ = binary.Write(w, binary.BigEndian, uint32(0))
	}
	if err := w.Flush(); err != nil {
		return fail(err)
	}
	reply, err := io.ReadAll(io.LimitReader(conn, maxReply))
	if err != nil {
		return fail(err)
	}
	text, ended := bytes.CutSuffix(reply, []byte{0})
	if !ended {
		return fail(errors.New("resposta incompleta"))
	}
	return string(text), nil
}
