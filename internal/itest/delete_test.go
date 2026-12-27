package itest

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"pmo-si/internal/audit"
	"pmo-si/internal/auth"
	"pmo-si/internal/identity"
	"pmo-si/internal/notify"
	"pmo-si/internal/project"
	"pmo-si/internal/settings"
)

// deleteFlow cobre os planos F4.1 (SIEM, eventos e TV) e F4.2 (exclusão). É o último: exclui dados de teste.
func deleteFlow(t *testing.T, p pools, users auth.PgUsers) {
	ctx := context.Background()
	w := newWorld(t, p, users)
	set, admin := settings.Store{Pool: p.app}, settings.Actor{ID: w.fab}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := p.app.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	// SIEM: só depois de ligar, só as categorias escolhidas, uma vez.
	w.ok(set.SetSIEM(ctx, admin, settings.SIEM{Enabled: true, Format: settings.FormatSyslog, Categories: []string{"project", "params"}}))
	secret := "Segredo-XYZ"
	id, acts := w.project("Projeto "+secret, "Atividade "+secret, "Removida "+secret)
	other, oacts := w.project("Outro projeto", "Espera")
	w.ok(w.st.AddDependency(ctx, as(w.carla), id, acts["Atividade "+secret].ID, project.DepInput{Kind: project.DepExternal, Party: "Fornecedor " + secret, Note: "Nota " + secret}))
	w.ok(w.st.AddDependency(ctx, as(w.carla), other, oacts["Espera"].ID, project.DepInput{Kind: project.DepActivity, TargetID: acts["Atividade "+secret].ID}))
	w.ok(w.st.RemoveActivity(ctx, as(w.carla), id, acts["Removida "+secret].ID, acts["Removida "+secret].Version, "Motivo "+secret))
	w.ok(w.st.SetReference(ctx, as(w.carla), id, "XYZ-1"))
	w.ok(w.st.Act(ctx, as(w.carla), id, project.OpComplete, project.StatusInProgress, "Concluído "+secret))
	time.Sleep(5500 * time.Millisecond) // a fila espera 5 s para não pular transação aberta
	for range 2 {
		w.ok(set.QueueSIEM(ctx))
	}
	queue, err := set.SIEMQueue(ctx, 500)
	w.ok(err)
	if len(queue) == 0 {
		t.Fatal("fila vazia")
	}
	for _, m := range queue {
		if strings.Contains(m.Payload, secret) || !strings.Contains(m.Payload, " project.") && !strings.Contains(m.Payload, " params.") {
			t.Errorf("mensagem indevida: %s", m.Payload)
		}
	}
	w.ok(set.SetSIEM(ctx, admin, settings.SIEM{Format: settings.FormatJSON}))

	// Exclusão (F4.2): só com nada em aberto; apaga a pessoa e mantém os logs.
	ident, byFab := identity.Store{Pool: p.app}, identity.Actor{ID: w.fab}
	has := func(what string, want int, sql string, args ...any) {
		t.Helper()
		if n := count(t, p.app, sql, args...); n != want {
			t.Errorf("%s: %d, esperado %d", what, n, want)
		}
	}
	person := func(login string) int64 {
		t.Helper()
		var id int64
		if err := p.app.QueryRow(ctx, `INSERT INTO pmo.users (subject, display_name, email) VALUES ($1, 'Pessoa `+secret+`', $1 || '@example.com') RETURNING id`, login).Scan(&id); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO pmo.user_groups SELECT $1, id FROM pmo.groups WHERE name IN ('Equipe SI', 'Gestão SI')`, id)
		return id
	}
	del := func(id int64) error { _, err := ident.DeleteUser(ctx, byFab, id); return err }

	busy, owner, approver, gone := person("exc.ocupada"), person("exc.dona"), person("exc.aprova"), person("exc.livre")
	exec(`UPDATE pmo.activities SET assignee_user_id = $1 WHERE id = $2`, busy, oacts["Espera"].ID)
	led, _ := w.project("Conduzido")
	exec(`UPDATE pmo.projects SET owner_user_id = $1 WHERE id = $2`, owner, led)
	ask, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Pedido", Objective: "Objetivo", OwnerID: w.carla, ApproverID: approver, Due: w.due}, true)
	w.ok(err)
	for what, id := range map[string]int64{"atividade aberta": busy, "projeto em andamento": owner, "pedido a aprovar": approver} {
		w.want(what, del(id), identity.ErrOpenDuties)
		has(what+": nada muda na recusa", 1, `SELECT count(*) FROM pmo.users WHERE id = $1 AND active AND deleted_at IS NULL`, id)
	}
	has("recusa fica registrada", 3, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'identity.user.delete' AND result = 'denied' AND detail->>'reason' = 'open_duties'`)
	w.want("root", del(w.root.ID), identity.ErrBreakGlass)
	w.want("a si mesmo", del(w.fab), identity.ErrSelfLockout)
	// Passado o trabalho adiante, a exclusão funciona.
	w.ok(w.st.Decide(ctx, as(approver), ask, project.Reject, "Reprovado no teste"))
	w.ok(del(approver))

	// Ninguém recebe trabalho no mesmo instante em que perde o acesso: a gravação espera e recusa.
	race, _ := w.project("Corrida")
	pl, err := w.st.Plan(ctx, race)
	w.ok(err)
	racers := 0
	for what, c := range map[string]struct {
		give func(id int64) error
		want error
	}{
		"responsável": {func(id int64) error {
			_, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Corrida 1", Objective: "Objetivo", OwnerID: id, ApproverID: w.ana, Due: w.due}, true)
			return err
		}, project.ErrOwnerRole},
		"aprovador": {func(id int64) error {
			_, err := w.st.Create(ctx, as(w.carla), project.Input{Risk: project.NoRisk(), Details: project.NotApplicable(), Title: "Corrida 2", Objective: "Objetivo", OwnerID: w.carla, ApproverID: id, Due: w.due}, true)
			return err
		}, project.ErrApproverRole},
		"atividade": {func(id int64) error {
			return w.st.CreateActivity(ctx, as(w.carla), race, project.ActivityInput{StageID: pl[0].ID, Title: "Corrida", AssigneeID: id, Due: w.due})
		}, project.ErrAssigneeRole},
		"troca de responsável": {func(id int64) error {
			return w.st.ChangeOwner(ctx, as(w.carla), race, project.StatusInProgress, w.carla, id, "Teste")
		}, project.ErrOwnerRole},
		"substituto": {func(id int64) error { return w.st.SetSubstitute(ctx, as(w.fab), w.bruno, id) }, project.ErrSubstitute},
	} {
		racers++
		id := person("exc.corrida." + strconv.Itoa(racers))
		tx, err := p.app.Begin(ctx)
		w.ok(err)
		_, err = tx.Exec(ctx, `SELECT 1 FROM pmo.users WHERE id = $1 FOR UPDATE`, id)
		w.ok(err)
		_, err = tx.Exec(ctx, `UPDATE pmo.users SET active = false WHERE id = $1`, id)
		w.ok(err)
		done := make(chan error, 1)
		go func() { done <- c.give(id) }()
		time.Sleep(300 * time.Millisecond)
		w.ok(tx.Commit(ctx))
		w.want("corrida: "+what, <-done, c.want)
	}

	// A pessoa livre deixa rastros em tudo que guarda o número dela.
	past, _ := w.project("Encerrado")
	exec(`UPDATE pmo.projects SET owner_user_id = $1 WHERE id = $2`, gone, past)
	w.ok(w.st.Act(ctx, as(gone), past, project.OpComplete, project.StatusInProgress, "Concluído"))
	w.ok(notify.Store{Pool: p.app, Projects: w.st}.SetPrefs(ctx, gone, notify.Prefs{Daily: true, Lang: "en-US"}))
	exec(`INSERT INTO pmo.approver_substitutes (approver_user_id, substitute_user_id, updated_by) VALUES ($1, $2, $3)`, gone, w.diego, w.fab)
	w.ok(audit.PgRecorder{Pool: p.app}.Record(ctx, audit.Event{ActorID: &gone, Type: audit.LoginSuccess, Result: audit.Success}))
	_, open, err := auth.NewSession(gone, time.Now().UTC())
	w.ok(err)
	w.ok(auth.PgSessions{Pool: p.app}.Create(ctx, open))
	hist := count(t, p.app, `SELECT count(*) FROM pmo.project_history`)
	logs := count(t, p.app, `SELECT count(*) FROM pmo.security_events WHERE actor_user_id = $1`, gone)

	w.ok(del(gone))
	for _, table := range []string{"users", "projects", "stages", "activities", "project_history", "security_events", "outbox", "siem_queue"} {
		has(table+" sem login nem e-mail", 0, `SELECT count(*) FROM pmo.`+table+` x WHERE x::text LIKE '%exc.livre%'`)
	}
	has("sem nome", 1, `SELECT count(*) FROM pmo.users WHERE id = $1 AND display_name = 'Usuário excluído ' || id AND NOT active AND password_hash IS NULL`, gone)
	for _, table := range []string{"sessions", "user_groups", "notification_preferences"} {
		has(table, 0, `SELECT count(*) FROM pmo.`+table+` WHERE user_id = $1`, gone)
	}
	has("substituto", 0, `SELECT count(*) FROM pmo.approver_substitutes WHERE approver_user_id = $1`, gone)
	has("histórico inteiro", hist, `SELECT count(*) FROM pmo.project_history`)
	has("logs da pessoa", logs, `SELECT count(*) FROM pmo.security_events WHERE actor_user_id = $1`, gone)
	has("evento da exclusão", 1, `SELECT count(*) FROM pmo.security_events WHERE event_type = 'identity.user.delete' AND result = 'success'
		AND actor_user_id = $1 AND detail = jsonb_build_object('user_id', $2::bigint::text)`, w.fab, gone)

	// Some das telas de administração e não volta.
	list, err := ident.ListUsers(ctx)
	w.ok(err)
	for _, u := range list {
		if u.ID == gone {
			t.Error("excluído ainda aparece na lista")
		}
	}
	if _, found, err := ident.GetUser(ctx, gone); err != nil || found {
		t.Errorf("excluído ainda abre: %v %v", found, err)
	}
	w.want("excluir de novo", del(gone), identity.ErrNotFound)
	_, err = ident.SetActive(ctx, byFab, gone, true)
	w.want("reativar", err, identity.ErrNotFound)
	mustFail(t, p.app, "reativar no banco", `UPDATE pmo.users SET active = true WHERE id = $1`, gone)
	mustFail(t, p.app, "histórico pela aplicação", `UPDATE pmo.project_history SET reason = 'x'`)
	mustFail(t, p.mig, "histórico pelo migrador", `UPDATE pmo.project_history SET reason = 'x'`)
	// O e-mail e o login ficam livres para outra pessoa.
	_, _, err = ident.CreateUser(ctx, byFab, identity.UserInput{Subject: "exc.livre", DisplayName: "Outra pessoa", Email: "exc.livre@example.com"})
	w.ok(err)

	// Eventos: filtro e continuação. O autor excluído aparece só como número.
	ev, err := set.Events(ctx, settings.EventFilter{Category: "auth"}, 1)
	w.ok(err)
	if len(ev) != 1 || !strings.HasPrefix(ev[0].Actor, "Usuário excluído ") {
		t.Fatalf("eventos: %+v", ev)
	}
	older, err := set.Events(ctx, settings.EventFilter{Category: "auth", Before: ev[0].ID}, 1)
	w.ok(err)
	if len(older) != 1 || older[0].ID >= ev[0].ID {
		t.Errorf("continuação: %+v", older)
	}

	// TV: trava, não expira por inatividade e destrava com a senha.
	ss, now := auth.PgSessions{Pool: p.app}, time.Now().UTC()
	_, sess, err := auth.NewSession(w.carla, now.Add(-2*time.Hour))
	w.ok(err)
	w.ok(ss.Create(ctx, sess))
	w.ok(ss.EnterTV(ctx, sess.IDHash, now))
	w.ok(ss.DeleteExpired(ctx, now))
	got, found, err := ss.Get(ctx, sess.IDHash)
	w.ok(err)
	if !found || !got.TVOnly || got.Check(now.Add(24*time.Hour)) != nil {
		t.Fatalf("sessão da TV: %+v", got)
	}
	w.ok(ss.MarkReauth(ctx, sess.IDHash, now))
	got, _, err = ss.Get(ctx, sess.IDHash)
	w.ok(err)
	if got.TVOnly || got.Check(now) != nil || got.Check(now.Add(auth.IdleTimeout)) == nil || got.ExpiresAt.After(now.Add(auth.AbsoluteLimit+time.Second)) {
		t.Errorf("sessão destravada: %+v", got)
	}
}
