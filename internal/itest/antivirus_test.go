package itest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/antivirus"
	"pmo-si/internal/antivirus/avtest"
	"pmo-si/internal/auth"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// testScanner é um antivírus falso: sem scan, tudo está limpo; com down, não responde.
type testScanner struct {
	scan func([]byte) (antivirus.Result, error)
	down bool
}

func (s testScanner) Scan(_ context.Context, b []byte) (antivirus.Result, error) {
	if s.down {
		return antivirus.Result{}, antivirus.ErrUnavailable
	}
	if s.scan == nil {
		return antivirus.Result{Status: antivirus.Clean, Engine: "ClamAV de teste/1"}, nil
	}
	return s.scan(b)
}

func (s testScanner) Status(context.Context) (antivirus.Status, error) {
	if s.down {
		return antivirus.Status{}, antivirus.ErrUnavailable
	}
	return antivirus.Status{Engine: "ClamAV de teste", Definitions: "1", Updated: time.Now()}, nil
}

// attach conclui a atividade pela tela, com um arquivo.
func (b *browser) attach(path string, version int, name string, content []byte) (int, string) {
	b.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"csrf": b.tok, "status": "done", "version": fmt.Sprint(version)} {
		_ = w.WriteField(k, v)
	}
	f, _ := w.CreateFormFile("file", name)
	_, _ = f.Write(content)
	_ = w.Close()
	return b.read(b.c.Post(b.srv.URL+path, w.FormDataContentType(), &buf))
}

var cleanPDF = []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF")

// antivirusFlow cobre a 14.5 com o banco de verdade.
func antivirusFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	id, acts := w.project("F14.5: antivírus", "A", "B")
	a := acts["A"]
	done := func(st project.Store, who project.Actor, name string, content []byte) error {
		return st.SetActivityStatus(ctx, who, id, a.ID, a.Version, project.StatusChange{Status: project.ActivityDone, File: &project.File{Name: name, Content: content}})
	}
	with := func(r antivirus.Result, err error) project.Store {
		r.Engine = "ClamAV de teste/1"
		return project.Store{Pool: p.app, Scanner: testScanner{scan: func([]byte) (antivirus.Result, error) { return r, err }}}
	}
	refused := func(reason string) int {
		return count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.evidence_refused' AND result = 'denied'
			AND detail->>'project_id' = $1 AND detail->>'activity_id' = $2 AND actor_user_id = $3 AND detail->>'reason' = $4`, itoa(id), itoa(a.ID), w.diego, reason)
	}
	stored := func() int {
		return count(t, p.app, `SELECT count(*) FROM pmo.activity_evidence WHERE activity_id = $1`, a.ID)
	}

	t.Run("recusas não guardam nada e ficam na trilha", func(t *testing.T) {
		for _, c := range []struct {
			name, file, reason string
			r                  antivirus.Result
			err, want          error
		}{
			{"ameaça", "nota.pdf", "infected", antivirus.Result{Status: antivirus.Infected, Threat: "Teste.Ameaca"}, nil, project.ErrInfected},
			{"senha", "nota.pdf", "password", antivirus.Result{Status: antivirus.Unverifiable, Threat: "password"}, nil, project.ErrFilePassword},
			{"limites", "nota.pdf", "limits", antivirus.Result{Status: antivirus.Unverifiable, Threat: "limits"}, nil, project.ErrFileLimits},
			{"ZIP quebrado", "nota.pdf", "invalid", antivirus.Result{Status: antivirus.Unverifiable, Threat: "invalid"}, nil, project.ErrFileUnreadable},
			{"fora do ar", "nota.pdf", "antivirus_unavailable", antivirus.Result{}, antivirus.ErrUnavailable, project.ErrScanUnavailable},
		} {
			w.want(c.name, done(with(c.r, c.err), as(w.diego), c.file, cleanPDF), c.want)
			if n := refused(c.reason); n != 1 {
				t.Errorf("%s: %d eventos", c.name, n)
			}
		}
		w.want("resultado desconhecido", done(with(antivirus.Result{Status: "talvez"}, nil), as(w.diego), "nota.pdf", cleanPDF), project.ErrScanUnavailable)
		w.want("sem antivírus configurado", done(project.Store{Pool: p.app}, as(w.diego), "nota.pdf", cleanPDF), project.ErrScanUnavailable)
		w.want("outro tipo, com ameaça", done(with(antivirus.Result{Status: antivirus.Infected, Threat: "Outra.Ameaca"}, nil), as(w.diego), "programa.exe", []byte("MZ")), project.ErrInfected)
		w.want("outro tipo, limpo", done(with(antivirus.Result{Status: antivirus.Clean}, nil), as(w.diego), "nota.txt", []byte("texto")), project.ErrEvidenceFile)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.evidence_refused' AND detail->>'file' = 'nota.pdf' AND detail->>'threat' = 'Teste.Ameaca'`); n != 1 {
			t.Errorf("nome do arquivo e ameaça na trilha: %d", n)
		}
		if n := stored(); n != 0 || w.activities(id)["A"].Status == project.ActivityDone {
			t.Errorf("guardou %d evidências", n)
		}
	})

	t.Run("quem não pode concluir é recusado antes da verificação", func(t *testing.T) {
		st := with(antivirus.Result{}, errors.New("não deveria verificar"))
		w.want("outra pessoa", done(st, as(w.bruno), "nota.pdf", cleanPDF), project.ErrNotAssignee)
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.activity_status' AND result = 'denied' AND actor_user_id = $1 AND detail->>'activity_id' = $2`, w.bruno, itoa(a.ID)); n != 1 {
			t.Errorf("recusa de quem não pode: %d eventos", n)
		}
	})

	t.Run("barreira no banco", func(t *testing.T) {
		_, err := p.app.Exec(ctx, `INSERT INTO pmo.activity_evidence (activity_id, activity_version, file_name, file_kind, file_sha256, file_content, created_by)
			VALUES ($1, 9, 'a.pdf', 'pdf', sha256('%PDF-1'::bytea), '%PDF-1'::bytea, $2)`, a.ID, w.diego)
		if err == nil || !strings.Contains(err.Error(), "sem verificação de vírus") {
			t.Errorf("arquivo sem verificação: %v", err)
		}
	})

	w.ok(done(w.st, as(w.diego), "limpo.pdf", cleanPDF))
	evs, err := w.st.Evidences(ctx, id)
	w.ok(err)
	if e := evs[a.ID][0]; !e.Downloadable() || e.ScannedAt == nil {
		t.Errorf("limpo: %+v", e)
	}
	mustFail(t, p.app, "mudar resultado", `UPDATE pmo.evidence_scans SET result = 'clean'`)
	mustFail(t, p.app, "apagar resultado", `DELETE FROM pmo.evidence_scans`)
	mustFail(t, p.mig, "truncar resultados", `TRUNCATE pmo.evidence_scans`)

	t.Run("evidências antigas", func(t *testing.T) { sweepFlow(t, p, w, id, acts["B"]) })
	t.Run("telas", func(t *testing.T) {
		s := newSiteWith(t, p, users, creds, testScanner{down: true})
		id, acts := w.project("F14.5: tela", "Tela")
		b := s.login("diego.ramos")
		b.get("/projetos/" + itoa(id))
		code, body := b.attach(fmt.Sprintf("/projetos/%d/atividades/%d/status", id, acts["Tela"].ID), acts["Tela"].Version, "nota.pdf", cleanPDF)
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "Tente mais tarde") {
			t.Errorf("fora do ar: %d", code)
		}
	})
	t.Run("ClamAV de verdade, pela tela", func(t *testing.T) { realClamdFlow(t, p, w, users, creds) })
}

// sweepFlow guarda arquivos como antes da 14.5 e confere a verificação única (S9).
func sweepFlow(t *testing.T, p pools, w world, id int64, act project.Activity) {
	ctx := context.Background()
	old := func(name, content string) int64 {
		t.Helper()
		var n int64
		tx, err := p.mig.Begin(ctx)
		w.ok(err)
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `ALTER TABLE pmo.activity_evidence DISABLE TRIGGER activity_evidence_require_scan`)
		w.ok(err)
		w.ok(tx.QueryRow(ctx, `INSERT INTO pmo.activity_evidence (activity_id, activity_version, file_name, file_kind, file_sha256, file_content, created_by)
			VALUES ($1, (SELECT count(*) + 100 FROM pmo.activity_evidence), $2, 'pdf', sha256($3::bytea), $3::bytea, $4) RETURNING id`, act.ID, name, []byte(content), w.diego).Scan(&n))
		_, err = tx.Exec(ctx, `ALTER TABLE pmo.activity_evidence ENABLE TRIGGER activity_evidence_require_scan`)
		w.ok(err)
		w.ok(tx.Commit(ctx))
		return n
	}
	clean, bad, locked, stuck := old("antigo.pdf", "%PDF-limpo"), old("ruim.pdf", "%PDF-ruim"), old("senha.pdf", "%PDF-senha"), old("lento.pdf", "%PDF-lento")
	open := func(evidence int64) error {
		_, _, err := w.st.EvidenceFile(ctx, as(w.carla), id, evidence)
		return err
	}
	w.want("antes da verificação", open(clean), project.ErrEvidenceBlocked)
	before, err := w.st.ScanCounts(ctx)
	w.ok(err)

	st := w.st
	st.Scanner = testScanner{down: true}
	w.want("fora do ar", st.SweepEvidence(ctx), antivirus.ErrUnavailable)
	if now, _ := w.st.ScanCounts(ctx); now != before {
		t.Errorf("fora do ar, nada muda: %+v", now)
	}
	scans, slow := 0, true
	st.Scanner = testScanner{scan: func(b []byte) (antivirus.Result, error) {
		scans++
		r := antivirus.Result{Status: antivirus.Clean, Engine: "ClamAV de teste/1"}
		switch string(b) {
		case "%PDF-ruim":
			r.Status, r.Threat = antivirus.Infected, "Teste.Antiga"
		case "%PDF-senha":
			r.Status, r.Threat = antivirus.Unverifiable, antivirus.ReasonPassword
		case "%PDF-lento":
			if slow {
				return antivirus.Result{}, antivirus.ErrUnavailable
			}
		}
		return r, nil
	}}
	w.want("um arquivo falha e os outros seguem", st.SweepEvidence(ctx), antivirus.ErrUnavailable)
	w.ok(open(clean))
	w.want("com ameaça", open(bad), project.ErrEvidenceBlocked)
	w.want("não verificável", open(locked), project.ErrEvidenceBlocked)
	w.want("ainda sem resultado", open(stuck), project.ErrEvidenceBlocked)
	slow = false
	w.ok(st.SweepEvidence(ctx))
	w.ok(open(stuck))
	n := scans
	w.ok(st.SweepEvidence(ctx))
	if scans != n {
		t.Errorf("verificou de novo: %d", scans-n)
	}
	after, err := w.st.ScanCounts(ctx)
	w.ok(err)
	if after.Pending != 0 || after.Clean != before.Clean+before.Pending-2 || after.Infected != before.Infected+1 || after.Unverifiable != before.Unverifiable+1 {
		t.Errorf("contagem: %+v, antes %+v", after, before)
	}
	for sql, want := range map[string]int{
		`event_type = 'project.evidence_blocked' AND detail->>'evidence_id' = '` + itoa(bad) + `' AND detail->>'file' = 'ruim.pdf' AND detail->>'threat' = 'Teste.Antiga' AND detail->>'user_id' = '` + itoa(w.diego) + `' AND actor_user_id IS NULL`: 1,
		`event_type = 'project.evidence_blocked' AND detail->>'evidence_id' = '` + itoa(locked) + `' AND detail->>'reason' = 'password'`:                                                                                                              1,
		`event_type = 'project.evidence_blocked' AND detail->>'evidence_id' = '` + itoa(clean) + `'`:                                                                                                                                                  0,
		`event_type = 'project.evidence_download' AND result = 'denied' AND detail->>'evidence_id' = '` + itoa(bad) + `' AND detail->>'reason' = 'scan_infected'`:                                                                                     1,
		`event_type = 'project.evidence_sweep' AND result = 'success'`:                                                                                                                                                                                2,
	} {
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE `+sql); n != want {
			t.Errorf("%s: %d eventos, esperado %d", sql, n, want)
		}
	}
	evs, err := w.st.Evidences(ctx, id)
	w.ok(err)
	if len(evs[act.ID]) != 4 {
		t.Errorf("os registros continuam guardados: %d", len(evs[act.ID]))
	}
}

// realClamdFlow confere os critérios de aceite com o ClamAV de verdade. Sem PMO_TEST_CLAMAV_ADDR, é pulado.
func realClamdFlow(t *testing.T, p pools, w world, users auth.PgUsers, creds []seed.Credential) {
	addr := os.Getenv("PMO_TEST_CLAMAV_ADDR")
	if addr == "" {
		t.Skip("PMO_TEST_CLAMAV_ADDR não definido")
	}
	c, err := antivirus.New(addr)
	w.ok(err)
	s := newSiteWith(t, p, users, creds, c)
	id, acts := w.project("F14.5: ClamAV", "PDF", "ZIP", "Recusas")
	b := s.login("diego.ramos")
	send := func(act, name string, content []byte) (int, string) {
		t.Helper()
		b.get("/projetos/" + itoa(id))
		return b.attach(fmt.Sprintf("/projetos/%d/atividades/%d/status", id, acts[act].ID), acts[act].Version, name, content)
	}
	inZip := avtest.Zip(t, map[string][]byte{"eicar.com": avtest.EICAR()})
	for _, f := range []struct {
		name    string
		content []byte
		msg     string
	}{
		{"eicar.com", avtest.EICAR(), "encontrou uma ameaça"},
		{"laudo.pdf", avtest.EICAR(), "encontrou uma ameaça"},
		{"eicar.zip", inZip, "encontrou uma ameaça"},
		{"duplo.zip", avtest.Zip(t, map[string][]byte{"dentro.zip": inZip, "nota.txt": []byte("texto")}), "encontrou uma ameaça"},
		{"senha.zip", avtest.LockedZip(t), "ZIP com senha"},
	} {
		code, body := send("Recusas", f.name, f.content)
		if code != http.StatusBadRequest || !strings.Contains(body, f.msg) {
			t.Errorf("%s: %d", f.name, code)
		}
		if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'project.evidence_refused' AND detail->>'file' = $1
			AND detail->>'project_id' = $2 AND actor_user_id = $3 AND ($1 = 'senha.zip' OR detail->>'threat' ILIKE '%eicar%')`, f.name, itoa(id), w.diego); n != 1 {
			t.Errorf("%s na trilha: %d", f.name, n)
		}
	}
	for act, f := range map[string]project.File{"PDF": {Name: "limpo.pdf", Content: cleanPDF},
		"ZIP": {Name: "limpo.zip", Content: avtest.Zip(t, map[string][]byte{"a.pdf": cleanPDF, "b.txt": []byte("texto")})}} {
		if code, _ := send(act, f.Name, f.Content); code != http.StatusSeeOther {
			t.Errorf("%s: %d", f.Name, code)
		}
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.activity_evidence e JOIN pmo.activities a ON a.id = e.activity_id WHERE a.project_id = $1`, id); n != 2 {
		t.Errorf("guardadas: %d, esperado 2", n)
	}
	_, body := b.get("/projetos/" + itoa(id))
	if strings.Count(body, "/evidencias/") != 2 {
		t.Error("os dois limpos têm link para baixar")
	}
}
