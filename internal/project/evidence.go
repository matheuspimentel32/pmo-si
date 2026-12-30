package project

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/audit"
)

// Evidência na conclusão da atividade (6.3, plano F6). Não muda nem é apagada: o banco recusa.

// MaxEvidence é o tamanho máximo do arquivo (igual ao CHECK da 0016).
const MaxEvidence = 10 << 20

const maxFileName = 150

// Eventos de segurança da evidência.
const (
	EvEvidenceAdd      = "project.evidence_add"
	EvEvidenceDownload = "project.evidence_download"
)

// Erros da evidência.
var (
	ErrEvidence     = errors.New("project: concluir a atividade exige comentário ou arquivo")
	ErrEvidenceFile = errors.New("project: arquivo de evidência inválido")
	// errWrongType: não é PDF nem ZIP. É recusado como os outros, mas antes passa pelo antivírus,
	// para a trilha dizer quando alguém tentou enviar uma ameaça (14.5).
	errWrongType = fmt.Errorf("%w: tipo", ErrEvidenceFile)
)

// File é um arquivo enviado. Nome e conteúdo não são confiáveis.
type File struct {
	Name    string
	Content []byte
}

// signatures são os primeiros bytes de cada tipo aceito.
var signatures = map[string][]byte{"pdf": []byte("%PDF-"), "zip": []byte("PK\x03\x04")}

// check devolve o nome limpo e o tipo; com errWrongType, só o nome. Extensão e conteúdo precisam concordar; quem abre o ZIP é o antivírus.
func (f File) check() (name, kind string, err error) {
	name = strings.TrimSpace(path.Base(strings.ReplaceAll(f.Name, `\`, "/")))
	kind = strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	if len(f.Content) > MaxEvidence || !validText(name, 1, maxFileName, false) {
		return "", "", ErrEvidenceFile
	}
	// Caracteres invisíveis (como os que invertem a ordem do texto) escondem a extensão verdadeira.
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) {
		return "", "", ErrEvidenceFile
	}
	if sig, ok := signatures[kind]; !ok || !bytes.HasPrefix(f.Content, sig) {
		return name, "", errWrongType
	}
	return name, kind, nil
}

// Evidence é a evidência de uma conclusão, sem o conteúdo do arquivo.
type Evidence struct {
	ID         int64
	ActivityID int64
	Comment    string
	FileName   string // vazio = só comentário
	Kind       string
	Size       int
	SHA256     string
	By         string
	At         time.Time
	Scan       string // resultado do antivírus (14.5); vazio = ainda não verificado
	Threat     string // ameaça, ou o motivo de não ser verificável
	ScannedAt  *time.Time
}

// KB é o tamanho em kilobytes, arredondado para cima.
func (e Evidence) KB() int { return (e.Size + 1023) / 1024 }

const evidenceSelect = `SELECT e.id, e.activity_id, coalesce(e.comment, ''), coalesce(e.file_name, ''), coalesce(e.file_kind, ''),
	coalesce(octet_length(e.file_content), 0), coalesce(encode(e.file_sha256, 'hex'), ''), u.display_name, e.created_at,
	coalesce(s.result, ''), coalesce(s.threat, ''), s.scanned_at
	FROM pmo.activity_evidence e JOIN pmo.activities a ON a.id = e.activity_id JOIN pmo.users u ON u.id = e.created_by
	LEFT JOIN pmo.evidence_scans s ON s.evidence_id = e.id `

func (e *Evidence) dest() []any {
	return []any{&e.ID, &e.ActivityID, &e.Comment, &e.FileName, &e.Kind, &e.Size, &e.SHA256, &e.By, &e.At, &e.Scan, &e.Threat, &e.ScannedAt}
}

// Evidences lista as evidências do projeto pela atividade, da mais antiga à mais nova.
func (s Store) Evidences(ctx context.Context, projectID int64) (map[int64][]Evidence, error) {
	rows, err := s.Pool.Query(ctx, evidenceSelect+`WHERE a.project_id = $1 ORDER BY e.id`, projectID)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Evidence{}
	var e Evidence
	_, err = pgx.ForEachRow(rows, e.dest(), func() error {
		out[e.ActivityID] = append(out[e.ActivityID], e)
		return nil
	})
	return out, err
}

// EvidenceFile busca o arquivo para download e grava o evento. Sem evento, não há arquivo.
// Sem verificação limpa também não: a tentativa fica na trilha.
func (s Store) EvidenceFile(ctx context.Context, a Actor, projectID, id int64) (Evidence, []byte, error) {
	var e Evidence
	var content []byte
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, evidenceSelect+`WHERE e.id = $1 AND a.project_id = $2 AND e.file_content IS NOT NULL`, id, projectID).Scan(e.dest()...)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !e.Downloadable() {
			return ErrEvidenceBlocked
		}
		if err := tx.QueryRow(ctx, `SELECT file_content FROM pmo.activity_evidence WHERE id = $1`, id).Scan(&content); err != nil {
			return err
		}
		if sum := sha256.Sum256(content); hex.EncodeToString(sum[:]) != e.SHA256 {
			return errors.New("project: a evidência não confere com o SHA-256 gravado")
		}
		return s.event(ctx, tx, a, EvEvidenceDownload, audit.Success, evidenceDetail(projectID, e))
	})
	if errors.Is(err, ErrEvidenceBlocked) {
		d := evidenceDetail(projectID, e)
		d["reason"] = "scan_" + e.ScanState()
		if err := s.event(ctx, s.Pool, a, EvEvidenceDownload, audit.Denied, d); err != nil {
			return Evidence{}, nil, err
		}
		s.log(a, EvEvidenceDownload, audit.Denied, nil)
	}
	if err != nil {
		return Evidence{}, nil, err
	}
	s.log(a, EvEvidenceDownload, audit.Success, nil)
	return e, content, nil
}

// evidenceDetail leva só ids, tamanho e resumo: o nome do arquivo pode ter dado pessoal.
func evidenceDetail(projectID int64, e Evidence) map[string]string {
	return map[string]string{"project_id": idText(projectID), "activity_id": idText(e.ActivityID),
		"evidence_id": idText(e.ID), "bytes": idText(int64(e.Size)), "sha256": e.SHA256}
}

// addEvidence grava a evidência da conclusão, antes da troca de status (o banco confere).
func (s Store) addEvidence(ctx context.Context, tx pgx.Tx, a Actor, projectID int64, act Activity, comment string, f *File, scan antivirus.Result) (Evidence, error) {
	e := Evidence{ActivityID: act.ID, Comment: comment}
	var name, kind *string
	var sum, content []byte
	if f != nil {
		n, k, err := f.check()
		if err != nil {
			return e, err
		}
		h := sha256.Sum256(f.Content)
		name, kind, sum, content = &n, &k, h[:], f.Content
		e.FileName, e.Kind, e.Size, e.SHA256 = n, k, len(content), hex.EncodeToString(sum)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO pmo.activity_evidence
		(activity_id, activity_version, comment, file_name, file_kind, file_sha256, file_content, created_by)
		VALUES ($1, $2, nullif($3, ''), $4, $5, $6, $7, $8) RETURNING id`,
		act.ID, act.Version+1, comment, name, kind, sum, content, a.ID).Scan(&e.ID); err != nil {
		return e, err
	}
	if f == nil {
		return e, nil
	}
	if _, err := addScan(ctx, tx, e.ID, scan, "upload"); err != nil { // o banco só aceita resultado limpo
		return e, err
	}
	return e, s.event(ctx, tx, a, EvEvidenceAdd, audit.Success, evidenceDetail(projectID, e))
}

// checkEvidence: concluir pede comentário ou arquivo; nos outros status não há arquivo.
func checkEvidence(status, comment string, f *File) error {
	if status != ActivityDone {
		if f != nil {
			return ErrEvidenceFile
		}
		return nil
	}
	if f != nil {
		_, _, err := f.check()
		return err
	}
	if comment == "" {
		return ErrEvidence
	}
	return nil
}
