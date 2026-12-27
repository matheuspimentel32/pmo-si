package audit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/netip"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
)

// Request é a origem do evento (OWASP Logging Cheat Sheet: quando, onde, quem e o quê).
// Todos os eventos da mesma requisição levam o mesmo ID.
type Request struct {
	ID        string
	IP        netip.Addr // inválido = origem desconhecida
	Method    string
	Path      string // sem a parte depois do "?", que pode ter código de login ou texto de busca
	UserAgent string
}

const maxField = 200

type requestKey struct{}

// WithRequest guarda a origem no contexto. Todo evento gravado com esse contexto a recebe.
func WithRequest(ctx context.Context, r Request) context.Context {
	return context.WithValue(ctx, requestKey{}, r)
}

// FromContext devolve a origem; vazia fora de uma requisição (comandos e tarefas do servidor).
func FromContext(ctx context.Context) Request {
	r, _ := ctx.Value(requestKey{}).(Request)
	return r
}

// NewRequest lê a origem de uma requisição HTTP.
func NewRequest(r *http.Request, trusted []netip.Prefix) Request {
	var id [16]byte
	_, _ = rand.Read(id[:]) // não falha desde o Go 1.24
	return Request{ID: hex.EncodeToString(id[:]), IP: ClientIP(r, trusted), Method: cleanMethod(r.Method),
		Path: clean(r.URL.Path), UserAgent: clean(r.UserAgent())}
}

// ClientIP devolve o IP de quem chamou. O X-Forwarded-For só vale quando a conexão vem de um proxy
// confiável, e é lido da direita para a esquerda até o primeiro endereço que não é proxy: o que está
// à esquerda foi escrito por quem chamou e pode ser falso.
func ClientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	ip := ap.Addr().Unmap().WithZone("")
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0 && isTrusted(ip, trusted); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		ip = next.Unmap().WithZone("")
	}
	return ip
}

func isTrusted(ip netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func cleanMethod(m string) string {
	if len(m) > 10 || strings.ContainsFunc(m, func(c rune) bool { return c < 'A' || c > 'Z' }) {
		return "OTHER"
	}
	return m
}

// clean troca caracteres de controle por espaço, para ninguém forjar linhas no registro, e limita o tamanho.
func clean(s string) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || !unicode.IsPrint(c) || c == unicode.ReplacementChar {
			return ' '
		}
		return c
	}, s)
	if r := []rune(s); len(r) > maxField {
		s = string(r[:maxField])
	}
	return s
}

// Execer é o pool ou a transação em que o evento é gravado.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Insert confere e grava o evento, com a origem que estiver no contexto. É o único INSERT da trilha.
func Insert(ctx context.Context, q Execer, e Event) error {
	detail, err := Validate(e)
	if err != nil {
		return err
	}
	r := FromContext(ctx)
	var ip *netip.Addr
	if r.IP.IsValid() {
		ip = &r.IP
	}
	_, err = q.Exec(ctx, `INSERT INTO pmo.security_events
		(actor_user_id, break_glass, event_type, result, detail, request_id, source_ip, http_method, path, user_agent)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''), $7, nullif($8, ''), nullif($9, ''), nullif($10, ''))`,
		e.ActorID, e.BreakGlass, e.Type, e.Result, detail, r.ID, ip, r.Method, r.Path, r.UserAgent)
	return err
}
