package settings

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
)

// EvJira é o evento da mudança do endereço do Jira.
const EvJira = "params.jira.update"

var jiraKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$`)

// CleanJiraKey tira espaços e põe em maiúsculas. ok = false se não parecer uma chave ("" é aceito).
func CleanJiraKey(s string) (string, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	return s, s == "" || jiraKeyRe.MatchString(s)
}

// CleanJiraURL confere o endereço: https, com servidor, sem usuário, consulta ou âncora ("" é aceito).
func CleanJiraURL(s string) (string, bool) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || strings.Contains(s, "#") || len(s) > 200 {
		return "", false
	}
	return u.String(), true
}

// JiraLink monta o endereço do ticket. Sem endereço configurado ou sem chave, "".
func JiraLink(base, key string) string {
	if base == "" || !jiraKeyRe.MatchString(key) {
		return ""
	}
	return base + "/browse/" + key
}

// GetJira lê o endereço configurado ("" = nenhum).
func (s Store) GetJira(ctx context.Context) (string, error) {
	var base string
	err := s.Pool.QueryRow(ctx, `SELECT coalesce(base_url, '') FROM pmo.jira_settings WHERE id`).Scan(&base)
	return base, err
}

// SetJira muda o endereço. O evento diz só o servidor, não o caminho.
func (s Store) SetJira(ctx context.Context, a Actor, base string) error {
	base, ok := CleanJiraURL(base)
	if !ok {
		return ErrInvalid
	}
	return s.change(ctx, a, EvJira, func(tx pgx.Tx) (map[string]string, error) {
		tag, err := tx.Exec(ctx, `UPDATE pmo.jira_settings SET base_url = nullif($1, ''), updated_at = now(), updated_by = $2
			WHERE id AND coalesce(base_url, '') <> $1`, base, a.ID)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNoChange
		}
		host := "none"
		if u, perr := url.Parse(base); perr == nil && u.Host != "" {
			host = u.Host
		}
		return map[string]string{"to_host": host}, err
	})
}
