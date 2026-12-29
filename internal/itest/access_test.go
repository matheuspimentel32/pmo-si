package itest

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/seed"
)

// accessFlow cobre o acesso por projeto (8.3) com o banco e as telas de verdade.
func accessFlow(t *testing.T, p pools, users auth.PgUsers, creds []seed.Credential) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	s := newSite(t, p, users, creds)
	eli, _, err := users.BySubject(ctx, "elisa.faria")
	w.ok(err)
	elisa := eli.ID
	if _, err := p.app.Exec(ctx, `UPDATE pmo.users SET failed_logins = 0, locked_until = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.app.Exec(ctx, `DELETE FROM pmo.approver_substitutes`); err != nil {
		t.Fatal(err)
	}
	var group int64
	w.ok(p.app.QueryRow(ctx, `INSERT INTO pmo.groups (name) VALUES ('Acompanham o projeto (8.3)') RETURNING id`).Scan(&group))
	var start time.Time
	w.ok(p.app.QueryRow(ctx, `SELECT now()`).Scan(&start))
	const secret = "F8.3: segredo restrito"

	// Rascunho restrito: só quem cadastrou mexe no acesso.
	in := project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: secret, Objective: "Objetivo", OwnerID: w.carla, ApproverID: w.ana, Due: w.due, Restricted: true}
	id, err := w.st.Create(ctx, as(w.carla), in)
	w.ok(err)
	sees := func(who int64) bool {
		t.Helper()
		ok, err := w.st.CanSee(ctx, as(who), id)
		w.ok(err)
		return ok
	}
	w.want("aprovador no rascunho", w.st.SetRestricted(ctx, as(w.ana), id, false), project.ErrNotAccessManager)
	w.ok(w.st.SetAccess(ctx, as(w.carla), id, elisa, 0, project.LevelView))
	w.want("mesmo nível", w.st.SetAccess(ctx, as(w.carla), id, elisa, 0, project.LevelView), project.ErrNoChange)
	w.want("root não entra na lista", w.st.SetAccess(ctx, as(w.carla), id, w.root.ID, 0, project.LevelView), project.ErrInvalid)
	w.want("grupo inexistente", w.st.SetAccess(ctx, as(w.carla), id, 0, 1<<40, project.LevelView), project.ErrInvalid)
	w.want("pessoa e grupo juntos", w.st.SetAccess(ctx, as(w.carla), id, elisa, group, project.LevelView), project.ErrInvalid)
	w.want("nível desconhecido", w.st.SetAccess(ctx, as(w.carla), id, elisa, 0, "admin"), project.ErrInvalid)

	// Aguardando decisão: o aprovador confere e muda; responsável não; quem foi adicionado ainda não vê.
	undo := p.fill(t, id, w.carla)
	w.ok(w.st.Submit(ctx, as(w.carla), id))
	undo()
	w.want("responsável enquanto aguarda", w.st.SetRestricted(ctx, as(w.carla), id, false), project.ErrNotAccessManager)
	if sees(elisa) || sees(w.bruno) || !sees(w.ana) || !sees(w.carla) {
		t.Error("aguardando: só os participantes")
	}
	w.ok(w.st.SetAccess(ctx, as(w.ana), id, 0, group, project.LevelComment))
	w.ok(w.st.Decide(ctx, as(w.ana), id, project.Approve, "Aprovado no teste"))
	if !sees(elisa) || sees(w.fab) || sees(w.diego) || sees(w.bruno) {
		t.Error("aprovado: quem foi adicionado vê; administrador e os demais, não")
	}
	if ok, _ := w.st.CanSee(ctx, w.root, id); !ok {
		t.Error("o root vê tudo")
	}

	// Substituto do aprovador e quem tem atividade são participantes.
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by) VALUES ($1, $2, $3)`, w.ana, w.bruno, w.fab); err != nil {
		t.Fatal(err)
	}
	if !sees(w.bruno) {
		t.Error("o substituto vê")
	}
	w.ok(w.st.SetAccess(ctx, as(w.bruno), id, w.diego, 0, project.LevelView))
	w.ok(w.st.SetAccess(ctx, as(w.carla), id, w.diego, 0, project.LevelComment))
	w.want("quem acompanha não muda o acesso", w.st.SetAccess(ctx, as(elisa), id, elisa, 0, project.LevelComment), project.ErrNotAccessManager)
	if _, err := p.app.Exec(ctx, `DELETE FROM pmo.approver_substitutes`); err != nil {
		t.Fatal(err)
	}

	// Comentário: nível da pessoa vence o do grupo; o do grupo vale para quem não está na lista.
	comment := func(who int64) error { return w.st.AddComment(ctx, as(who), id, "Olá") }
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.user_groups (user_id, group_id) VALUES ($1, $3), ($2, $3)`, elisa, w.fab, group); err != nil {
		t.Fatal(err)
	}
	w.want("pessoa em 'só acompanhar', grupo em 'comentar'", comment(elisa), project.ErrNotCommenter)
	w.ok(comment(w.fab)) // administrador, sem papel que comenta: vale o nível do grupo
	w.ok(comment(w.diego))
	w.ok(w.st.SetAccess(ctx, as(w.carla), id, w.diego, 0, project.LevelView))
	w.want("nível baixado", comment(w.diego), project.ErrNotCommenter)
	acc, err := w.st.Access(ctx, id)
	w.ok(err)
	for _, e := range acc {
		if e.UserID == w.diego || e.IsGroup() {
			w.ok(w.st.RemoveAccess(ctx, as(w.ana), id, e.ID))
			w.want("tirar de novo", w.st.RemoveAccess(ctx, as(w.ana), id, e.ID), project.ErrNoChange)
		}
	}
	w.want("fora do projeto não comenta", comment(w.diego), project.ErrNotCommenter)
	if len(acc) != 3 || sees(w.diego) || sees(w.fab) || !sees(elisa) {
		t.Errorf("depois de tirar: %+v", acc)
	}

	// Um projeto aberto que depende do restrito: quem não vê o restrito não lê o título em lugar nenhum.
	openID, openActs := w.project("F8.3: projeto aberto", "Espera")
	w.ok(w.st.AddDependency(ctx, as(w.carla), openID, openActs["Espera"].ID, project.DepInput{Kind: project.DepProject, TargetID: id}))
	deps, err := w.st.Dependencies(ctx, as(w.diego), openID)
	w.ok(err)
	if d := deps[openActs["Espera"].ID][0]; !d.Hidden || d.Target != "" || d.Ball != "" || d.ProjectID != 0 {
		t.Errorf("dependência mostra o restrito: %+v", d)
	}
	w.ok(w.st.CreateStage(ctx, as(w.carla), id, "Etapa"))
	pl, err := w.st.Plan(ctx, id)
	w.ok(err)
	act := func(title string, who int64) {
		w.ok(w.st.CreateActivity(ctx, as(w.carla), id, project.ActivityInput{StageID: pl[0].ID, Title: title, AssigneeID: who, Due: w.due}))
	}
	act(secret+" atividade", w.carla)
	target := w.activities(id)[secret+" atividade"].ID

	for who, in := range map[int64]bool{w.carla: true, w.ana: true, elisa: true, w.diego: false, w.fab: false} { // o Início mostra só 20; aqui vale a lista inteira
		list, err := w.st.MyProjects(ctx, as(who))
		w.ok(err)
		if slices.ContainsFunc(list, func(m project.MyProject) bool { return m.ID == id }) != in {
			t.Errorf("Meus projetos da pessoa %d: esperado %t", who, in)
		}
	}
	paths := []string{"/", "/projetos", "/projetos?q=segredo", "/relatorios/projetos.csv", "/relatorios/atividades.csv", "/travando", "/meus-itens", "/alertas",
		"/projetos/" + itoa(openID), "/projetos/" + itoa(openID) + "/exportar", "/projetos/" + itoa(openID) + "/exportar.csv",
		"/projetos/" + itoa(openID) + "/atividades/" + itoa(openActs["Espera"].ID) + "/dependencias"}
	base := "/projetos/" + itoa(id)
	browsers := map[string]*browser{}
	for name, in := range map[string]bool{"carla.nunes": true, "ana.prado": true, "elisa.faria": true, "diego.ramos": false, "fabio.lins": false, "bruno.teles": false} {
		b := s.login(name)
		browsers[name] = b
		for _, path := range []string{"", "/exportar", "/exportar.csv"} {
			if code, _ := b.get(base + path); (code == http.StatusOK) != in || !in && code != http.StatusNotFound {
				t.Errorf("%s em %q: %d", name, path, code)
			}
		}
		for _, path := range append(slices.Clone(paths), "/painel") {
			code, body := b.get(path)
			if !in && strings.Contains(body, secret) {
				t.Errorf("%s lê o título do restrito em %s", name, path)
			}
			if in && path == "/projetos" && (code != 200 || !strings.Contains(body, secret)) {
				t.Errorf("%s deveria ver o restrito na lista: %d", name, code)
			}
		}
		if _, body := b.get("/painel/tv"); strings.Contains(body, secret) {
			t.Errorf("%s: o modo TV mostra projeto restrito", name)
		}
	}
	if code, _ := browsers["diego.ramos"].post(base+"/comentarios", url.Values{"body": {"Intruso"}}); code != http.StatusNotFound {
		t.Errorf("comentário de fora: %d", code)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'access.denied' AND detail->>'reason' = 'restricted'`); n == 0 {
		t.Error("a recusa deveria virar evento")
	}
	// Quem conduz outro projeto não usa o id do restrito como dependência nem descobre que ele existe.
	if _, err := p.app.Exec(ctx, `UPDATE pmo.projects SET owner_user_id = $2 WHERE id = $1`, openID, w.bruno); err != nil {
		t.Fatal(err)
	}
	var hasManage bool
	w.ok(p.app.QueryRow(ctx, `SELECT `+project.HasPerm("$1::bigint", "'project.manage'"), w.bruno).Scan(&hasManage))
	if hasManage {
		for kind, tid := range map[string]int64{project.DepActivity: target, project.DepProject: id} {
			w.want("dependência às cegas: "+kind, w.st.AddDependency(ctx, as(w.bruno), openID, openActs["Espera"].ID, project.DepInput{Kind: kind, TargetID: tid}), project.ErrInvalid)
		}
	} else {
		for kind, tid := range map[string]int64{project.DepActivity: target, project.DepProject: id} {
			w.want("root vê o alvo: "+kind, w.st.AddDependency(ctx, w.root, openID, openActs["Espera"].ID, project.DepInput{Kind: kind, TargetID: tid}), map[string]error{project.DepActivity: nil, project.DepProject: project.ErrDepExists}[kind])
		}
	}

	// Alertas: o canal do Teams não leva o restrito e o resumo semanal conta só o que a pessoa vê.
	later := project.Today(time.Now()).AddDate(0, 0, 90).Add(15 * time.Hour)
	n := notify.Store{Pool: p.app, Projects: w.st, Now: func() time.Time { return later }}
	if _, err := p.mig.Exec(ctx, `ALTER TABLE pmo.outbox DISABLE TRIGGER USER; DELETE FROM pmo.outbox; ALTER TABLE pmo.outbox ENABLE TRIGGER USER`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.app.Exec(ctx, `UPDATE pmo.teams_settings SET enabled = true`); err != nil {
		t.Fatal(err)
	}
	// Bruno aprova projetos e quer o resumo, como Ana.
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.user_groups (user_id, group_id) SELECT $2, group_id FROM pmo.user_groups WHERE user_id = $1 ON CONFLICT DO NOTHING`, w.ana, w.bruno); err != nil {
		t.Fatal(err)
	}
	for _, who := range []int64{w.ana, w.bruno} {
		w.ok(n.SetPrefs(ctx, who, notify.Prefs{Weekly: true, Lang: "pt-BR"}))
	}
	// A janela do canal é de 7 dias: a varredura roda "amanhã" para pegar a aprovação de hoje.
	later = project.Today(time.Now()).AddDate(0, 0, 1).Add(15 * time.Hour)
	// O canal leva até 50 novidades: a última mensagem fica marcada no começo deste teste.
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.outbox (channel, kind, lang, items, dedupe_key, created_at) VALUES ('teams', 'team', 'pt-BR', '[{"event":"team_block"}]', 'teste-f83', $1)`, start); err != nil {
		t.Fatal(err)
	}
	w.ok(n.Scan(ctx))
	if c := count(t, p.app, `SELECT count(*) FROM pmo.outbox WHERE kind = 'team' AND items @> jsonb_build_array(jsonb_build_object('project_id', $1::bigint))`, id); c != 0 {
		t.Error("projeto restrito no canal do Teams")
	}
	if c := count(t, p.app, `SELECT count(*) FROM pmo.outbox WHERE kind = 'team' AND items @> jsonb_build_array(jsonb_build_object('project_id', $1::bigint))`, openID); c != 1 {
		t.Errorf("o projeto aberto deveria estar no canal: %d", c)
	}
	total := func(who int64) (n int) {
		t.Helper()
		w.ok(p.app.QueryRow(ctx, `SELECT coalesce(sum((i->>'count')::int), 0) FROM pmo.outbox o, jsonb_array_elements(o.items) i
			WHERE o.kind = 'weekly' AND o.user_id = $1`, who).Scan(&n))
		return n
	}
	if a, b := total(w.ana), total(w.bruno); a != b+1 || b == 0 {
		t.Errorf("resumo semanal: aprovadora do restrito %d, outro aprovador %d", a, b)
	}

	// Abrir de novo, com histórico e eventos só com ids.
	w.ok(w.st.SetRestricted(ctx, as(w.carla), id, false))
	w.want("já aberto", w.st.SetRestricted(ctx, as(w.carla), id, false), project.ErrNoChange)
	if !sees(w.diego) {
		t.Error("aberto: todos com project.view")
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type LIKE 'project.access_%' AND result = 'success' AND detail->>'project_id' = $1`, itoa(id)); n != 9 {
		t.Errorf("eventos de acesso: %d", n)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE event_type LIKE 'project.access_%' AND detail::text ~* 'elisa|diego|acompanham'`); n != 0 {
		t.Error("evento com nome de pessoa ou grupo")
	}
	h, err := w.st.History(ctx, as(w.carla), id)
	w.ok(err)
	names := ""
	for _, e := range h {
		for _, c := range e.Changes {
			names += c.Field + "=" + c.To + ";"
		}
	}
	for _, want := range []string{"visibility=restricted;", "visibility=open;", "access=Elisa Faria;", "access=Acompanham o projeto (8.3);", "level=comment;"} {
		if !strings.Contains(names, want) {
			t.Errorf("histórico sem %q: %s", want, names)
		}
	}

	// Usuário excluído sai da lista.
	res, err := p.app.Exec(ctx, `INSERT INTO pmo.users (subject, display_name, email) VALUES ('sai.lista', 'Sai Lista', 'sai.lista@example.com')`)
	if err != nil || res.RowsAffected() != 1 {
		t.Fatal(err)
	}
	gone, _, err := users.BySubject(ctx, "sai.lista")
	w.ok(err)
	if _, err := p.app.Exec(ctx, `INSERT INTO pmo.project_access (project_id, user_id, level) VALUES ($1, $2, 'view')`, id, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := (identity.Store{Pool: p.app}).DeleteUser(ctx, identity.Actor{ID: w.root.ID, BreakGlass: true}, gone.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, p.app, `SELECT count(*) FROM pmo.project_access WHERE user_id = $1`, gone.ID); n != 0 {
		t.Error("excluído continua na lista")
	}
}
