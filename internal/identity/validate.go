// Package identity mantém usuários, grupos, membros e papéis de grupo (funcionalidade 1.1b).
//
// Toda gravação acontece numa transação junto com o seu evento de segurança:
// não existe mudança sem registro. A entrada vem da tela e é tratada como não confiável.
package identity

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limites iguais aos CHECK da migração 0001.
const (
	maxSubject     = 255
	maxDisplayName = 200
	maxEmail       = 254
	maxGroupName   = 100
	maxGroupDesc   = 500
)

// UserInput é o formulário de usuário. O subject só vale na criação (S3).
type UserInput struct {
	Subject     string
	DisplayName string
	Email       string
}

// GroupInput é o formulário de grupo.
type GroupInput struct {
	Name        string
	Description string
}

// FieldErrors liga o campo à chave de mensagem do dicionário.
type FieldErrors map[string]string

// Clean tira espaços das pontas de todos os campos.
func (in UserInput) Clean() UserInput {
	return UserInput{strings.TrimSpace(in.Subject), strings.TrimSpace(in.DisplayName), strings.TrimSpace(in.Email)}
}

// Clean tira espaços das pontas de todos os campos.
func (in GroupInput) Clean() GroupInput {
	return GroupInput{strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)}
}

// ValidateUser confere o formulário. withSubject = true na criação.
func ValidateUser(in UserInput, withSubject bool) FieldErrors {
	errs := FieldErrors{}
	if withSubject && !validSubject(in.Subject) {
		errs["subject"] = "identity.err.subject"
	}
	if !validText(in.DisplayName, 1, maxDisplayName) {
		errs["display_name"] = "identity.err.display_name"
	}
	if !ValidEmail(in.Email) {
		errs["email"] = "identity.err.email"
	}
	return errs
}

// ValidateGroup confere o formulário de grupo.
func ValidateGroup(in GroupInput) FieldErrors {
	errs := FieldErrors{}
	if !validText(in.Name, 1, maxGroupName) {
		errs["name"] = "identity.err.group_name"
	}
	if !validText(in.Description, 0, maxGroupDesc) {
		errs["description"] = "identity.err.group_desc"
	}
	return errs
}

// validText aceita texto UTF-8 de min a max caracteres, sem caracteres de controle.
func validText(s string, min, max int) bool {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < min || n > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validSubject aceita letras ASCII, dígitos e . _ @ - (formato de identificador de provedor).
func validSubject(s string) bool {
	if s == "" || len(s) > maxSubject {
		return false
	}
	for _, r := range s {
		ok := r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._@-", r))
		if !ok {
			return false
		}
	}
	return true
}

// ValidEmail faz uma checagem simples: um @, partes não vazias, sem espaço nem controle.
func ValidEmail(s string) bool {
	if !validText(s, 3, maxEmail) || strings.Count(s, "@") != 1 {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	if local == "" || domain == "" || !strings.Contains(domain, ".") ||
		strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsSpace)
}
