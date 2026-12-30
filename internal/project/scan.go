package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/audit"
)

// Verificação de vírus das evidências (14.5, plano F14). Sem resultado limpo, o arquivo não é guardado nem baixado.

// Scanner é o antivírus. *antivirus.Client atende.
type Scanner interface {
	Scan(ctx context.Context, content []byte) (antivirus.Result, error)
	Status(ctx context.Context) (antivirus.Status, error)
}

// Eventos da verificação. A recusa e o bloqueio levam o nome do arquivo, exceção aprovada no plano F14 (S8).
const (
	EvEvidenceRefused = "project.evidence_refused" // envio recusado: nada foi guardado
	EvEvidenceBlocked = "project.evidence_blocked" // evidência antiga que não pode mais ser baixada
	EvEvidenceSweep   = "project.evidence_sweep"   // verificação das evidências antigas
)

// Erros da verificação.
var (
	ErrInfected        = errors.New("project: ameaça encontrada no arquivo")
	ErrFilePassword    = errors.New("project: ZIP com senha não pode ser verificado")
	ErrFileLimits      = errors.New("project: ZIP acima dos limites da verificação")
	ErrFileUnreadable  = errors.New("project: ZIP que não pode ser aberto para verificação")
	ErrScanUnavailable = errors.New("project: antivírus indisponível")
	ErrEvidenceBlocked = errors.New("project: evidência sem verificação limpa")
)

// ScanPending é a situação do arquivo que ainda não foi verificado.
const ScanPending = "pending"

// threatInEvent limita o nome da ameaça no evento, que tem tamanho máximo.
const threatInEvent = 100

// ScanState é a situação do arquivo: pending, clean, infected ou unverifiable. Vazio = evidência sem arquivo.
func (e Evidence) ScanState() string {
	switch {
	case e.FileName == "":
		return ""
	case e.Scan == "":
		return ScanPending
	}
	return e.Scan
}

// Downloadable diz se o arquivo pode ser baixado: só com verificação limpa.
func (e Evidence) Downloadable() bool { return e.ScanState() == antivirus.Clean }

// scanFile verifica o arquivo enviado, de qualquer tipo. A recusa vai para a trilha; sem registro, o erro é o da gravação.
func (s Store) scanFile(ctx context.Context, a Actor, projectID, activityID int64, f *File) (antivirus.Result, error) {
	name, _, err := f.check()
	if err != nil && !errors.Is(err, errWrongType) {
		return antivirus.Result{}, err
	}
	var r antivirus.Result
	err = antivirus.ErrUnavailable
	if s.Scanner != nil {
		r, err = s.Scanner.Scan(ctx, f.Content)
	}
	refusal, reason := scanRefusal(r, err)
	if refusal == nil {
		return r, nil
	}
	if err != nil {
		s.log(a, EvEvidenceRefused, audit.Denied, err)
	}
	sum := sha256.Sum256(f.Content)
	d := map[string]string{"project_id": idText(projectID), "activity_id": idText(activityID), "file": name,
		"bytes": strconv.Itoa(len(f.Content)), "sha256": hex.EncodeToString(sum[:]), "reason": reason}
	if refusal == ErrInfected {
		d["threat"] = cutText(r.Threat, threatInEvent)
	}
	// A pessoa pode ter desistido de esperar: o registro não depende dela.
	if err := s.event(context.WithoutCancel(ctx), s.Pool, a, EvEvidenceRefused, audit.Denied, d); err != nil {
		return antivirus.Result{}, err
	}
	return antivirus.Result{}, refusal
}

// scanRefusal traduz o resultado em recusa. Só o resultado limpo devolve nil; o desconhecido é recusado.
func scanRefusal(r antivirus.Result, err error) (error, string) {
	switch {
	case err != nil:
		return ErrScanUnavailable, "antivirus_unavailable"
	case r.Status == antivirus.Clean:
		return nil, ""
	case r.Status == antivirus.Infected:
		return ErrInfected, "infected"
	case r.Status == antivirus.Unverifiable && r.Threat == antivirus.ReasonPassword:
		return ErrFilePassword, r.Threat
	case r.Status == antivirus.Unverifiable && r.Threat == antivirus.ReasonLimits:
		return ErrFileLimits, r.Threat
	case r.Status == antivirus.Unverifiable:
		return ErrFileUnreadable, antivirus.ReasonInvalid
	}
	return ErrScanUnavailable, "antivirus_unavailable"
}

func cutText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// addScan grava o resultado; false quando a evidência já tinha um.
func addScan(ctx context.Context, tx pgx.Tx, evidenceID int64, r antivirus.Result, origin string) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO pmo.evidence_scans (evidence_id, result, threat, engine, origin)
		VALUES ($1, $2, nullif($3, ''), $4, $5) ON CONFLICT (evidence_id) DO NOTHING`, evidenceID, r.Status, r.Threat, r.Engine, origin)
	return tag.RowsAffected() == 1, err
}

// ScanCounts conta os arquivos de evidência por situação.
type ScanCounts struct{ Pending, Clean, Infected, Unverifiable int }

// ScanCounts lê as contagens para a tela do antivírus.
func (s Store) ScanCounts(ctx context.Context) (ScanCounts, error) {
	var c ScanCounts
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE s.result IS NULL), count(*) FILTER (WHERE s.result = 'clean'),
		count(*) FILTER (WHERE s.result = 'infected'), count(*) FILTER (WHERE s.result = 'unverifiable')
		FROM pmo.activity_evidence e LEFT JOIN pmo.evidence_scans s ON s.evidence_id = e.id
		WHERE e.file_content IS NOT NULL`).Scan(&c.Pending, &c.Clean, &c.Infected, &c.Unverifiable)
	return c, err
}

// oldFile é uma evidência guardada antes da 14.5.
type oldFile struct {
	Evidence
	projectID, sentBy int64
	content           []byte
}

// SweepEvidence verifica uma vez os arquivos guardados antes do antivírus (S9), um por vez. Com o antivírus fora
// do ar, para e tenta na próxima; arquivo que falha sozinho não impede os outros e continua bloqueado.
func (s Store) SweepEvidence(ctx context.Context) error {
	if s.Scanner == nil {
		return nil
	}
	count := map[string]int{}
	var last int64
	var failed error
	for {
		f, found, err := s.nextUnscanned(ctx, last)
		if err != nil {
			return err
		}
		if !found {
			break
		}
		last = f.ID
		r, err := s.Scanner.Scan(ctx, f.content)
		if err != nil {
			failed = err
			if _, down := s.Scanner.Status(ctx); down != nil {
				break
			}
			continue
		}
		saved, err := s.saveSweep(ctx, f, r)
		if err != nil {
			return err
		}
		if saved {
			count[r.Status]++
		}
	}
	if len(count) > 0 {
		if err := audit.Insert(ctx, s.Pool, audit.Event{Type: EvEvidenceSweep, Result: audit.Success, Detail: map[string]string{
			"clean": strconv.Itoa(count[antivirus.Clean]), "infected": strconv.Itoa(count[antivirus.Infected]),
			"unverifiable": strconv.Itoa(count[antivirus.Unverifiable])}}); err != nil {
			return err
		}
	}
	return failed
}

func (s Store) nextUnscanned(ctx context.Context, after int64) (oldFile, bool, error) {
	var f oldFile
	err := s.Pool.QueryRow(ctx, `SELECT e.id, e.activity_id, a.project_id, e.created_by, e.file_name, encode(e.file_sha256, 'hex'), e.file_content
		FROM pmo.activity_evidence e JOIN pmo.activities a ON a.id = e.activity_id
		WHERE e.id > $1 AND e.file_content IS NOT NULL AND NOT EXISTS (SELECT 1 FROM pmo.evidence_scans s WHERE s.evidence_id = e.id)
		ORDER BY e.id LIMIT 1`, after).Scan(&f.ID, &f.ActivityID, &f.projectID, &f.sentBy, &f.FileName, &f.SHA256, &f.content)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, false, nil
	}
	f.Size = len(f.content)
	return f, err == nil, err
}

// saveSweep grava o resultado e, quando não é limpo, o evento do bloqueio, na mesma transação.
func (s Store) saveSweep(ctx context.Context, f oldFile, r antivirus.Result) (bool, error) {
	saved := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		if saved, err = addScan(ctx, tx, f.ID, r, "sweep"); err != nil || !saved || r.Status == antivirus.Clean {
			return err
		}
		d := evidenceDetail(f.projectID, f.Evidence)
		_, d["reason"] = scanRefusal(r, nil)
		d["file"], d["user_id"] = f.FileName, idText(f.sentBy)
		if r.Status == antivirus.Infected {
			d["threat"] = cutText(r.Threat, threatInEvent)
		}
		return audit.Insert(ctx, tx, audit.Event{Type: EvEvidenceBlocked, Result: audit.Denied, Detail: d})
	})
	return saved && err == nil, err
}
