-- Migração 0011: a anonimização alcança só dados pessoais, e só os que o administrador marcar
-- (plano F4.1b, pedido do dono em 2026-12-22). Título, etapas, atividades e Jira não são mais alterados.

-- 1. Natureza dos dados. Vazio (padrão) = nada é anonimizado -------------------------------

ALTER TABLE pmo.retention_settings ADD COLUMN data_kinds text[] NOT NULL DEFAULT '{}'
  CONSTRAINT retention_kinds_valid
  CHECK (data_kinds <@ ARRAY['person_name', 'person_email', 'person_login', 'external_party', 'free_text']);

-- A regra mudou: um prazo definido na regra antiga é desligado, para ser escolhido de novo.
UPDATE pmo.retention_settings SET user_days = NULL, project_days = NULL;

-- Prazo sem nenhum dado marcado daria a impressão de estar ligado.
ALTER TABLE pmo.retention_settings
  ADD CONSTRAINT retention_user_needs_kind
    CHECK (user_days IS NULL OR data_kinds && ARRAY['person_name', 'person_email', 'person_login']),
  ADD CONSTRAINT retention_project_needs_kind
    CHECK (project_days IS NULL OR data_kinds && ARRAY['external_party', 'free_text']);

-- 2. O que já foi anonimizado em cada item: marcar mais um tipo depois alcança os antigos ---

ALTER TABLE pmo.users    ADD COLUMN anonymized_kinds text[] NOT NULL DEFAULT '{}';
ALTER TABLE pmo.projects ADD COLUMN anonymized_kinds text[] NOT NULL DEFAULT '{}';
UPDATE pmo.users    SET anonymized_kinds = ARRAY['person_email', 'person_login', 'person_name'] WHERE anonymized_at IS NOT NULL;
UPDATE pmo.projects SET anonymized_kinds = ARRAY['external_party', 'free_text'] WHERE anonymized_at IS NOT NULL;

-- 3. Mesma função da 0010 (sem parâmetro: a aplicação não escolhe o alvo), com a nova regra --

CREATE OR REPLACE FUNCTION pmo.anonymize_due() RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pmo, pg_temp AS $$
DECLARE
  cfg           pmo.retention_settings%ROWTYPE;
  person_kinds  text[];
  project_kinds text[];
  item          record;
  total         integer := 0;
BEGIN
  SELECT * INTO cfg FROM pmo.retention_settings WHERE id FOR UPDATE;
  person_kinds  := ARRAY(SELECT k FROM unnest(cfg.data_kinds) k WHERE k IN ('person_name', 'person_email', 'person_login') ORDER BY k);
  project_kinds := ARRAY(SELECT k FROM unnest(cfg.data_kinds) k WHERE k IN ('external_party', 'free_text') ORDER BY k);
  PERFORM set_config('pmo.anonymizing', 'on', true);

  -- Projeto arquivado há mais de N dias: só os campos que podem citar pessoas.
  FOR item IN SELECT p.id, ARRAY(SELECT k FROM unnest(project_kinds) k WHERE k <> ALL (p.anonymized_kinds)) AS todo
      FROM pmo.projects p
      WHERE cfg.project_days IS NOT NULL AND p.archived AND NOT (project_kinds <@ p.anonymized_kinds)
        AND p.updated_at <= now() - make_interval(days => cfg.project_days)
      ORDER BY p.id LIMIT 100 FOR UPDATE LOOP
    IF 'external_party' = ANY (item.todo) THEN
      -- O nome externo também fica no histórico da dependência.
      UPDATE pmo.project_history h SET detail = h.detail - 'to_dependency'
        FROM pmo.dependencies d
        WHERE h.project_id = item.id AND h.detail->>'dependency_id' = d.id::text AND d.kind = 'external';
      UPDATE pmo.dependencies d SET external_party = 'Anonimizado'
        FROM pmo.activities a WHERE a.id = d.activity_id AND a.project_id = item.id AND d.kind = 'external';
    END IF;
    IF 'free_text' = ANY (item.todo) THEN
      UPDATE pmo.projects SET objective = 'Anonimizado' WHERE id = item.id;
      UPDATE pmo.dependencies d SET note = NULL
        FROM pmo.activities a WHERE a.id = d.activity_id AND a.project_id = item.id AND d.note IS NOT NULL;
      UPDATE pmo.project_history SET reason = 'Anonimizado' WHERE project_id = item.id AND reason IS NOT NULL;
    END IF;
    UPDATE pmo.projects SET anonymized_at = now(), anonymized_kinds = anonymized_kinds || item.todo WHERE id = item.id;
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'project', 'item_id', item.id::text, 'rule_days', cfg.project_days::text,
        'data', array_to_string(item.todo, ',')));
    total := total + 1;
  END LOOP;

  -- Pessoa desativada há mais de N dias e sem projeto em aberto.
  FOR item IN SELECT u.id, ARRAY(SELECT k FROM unnest(person_kinds) k WHERE k <> ALL (u.anonymized_kinds)) AS todo
      FROM pmo.users u
      WHERE cfg.user_days IS NOT NULL AND NOT u.active AND NOT u.is_break_glass AND NOT (person_kinds <@ u.anonymized_kinds)
        AND u.updated_at <= now() - make_interval(days => cfg.user_days)
        AND NOT EXISTS (SELECT 1 FROM pmo.projects p WHERE u.id IN (p.requester_user_id, p.owner_user_id, p.approver_user_id)
                          AND p.status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked'))
        AND NOT EXISTS (SELECT 1 FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
                         WHERE a.assignee_user_id = u.id AND a.removed_at IS NULL AND a.status <> 'done'
                           AND p.status IN ('in_progress', 'paused', 'blocked'))
      ORDER BY u.id LIMIT 100 FOR UPDATE LOOP
    UPDATE pmo.users SET
      display_name = CASE WHEN 'person_name'  = ANY (item.todo) THEN 'Pessoa anonimizada ' || item.id ELSE display_name END,
      email        = CASE WHEN 'person_email' = ANY (item.todo) THEN 'anon-' || item.id || '@anonimizado.invalid' ELSE email END,
      subject      = CASE WHEN 'person_login' = ANY (item.todo) THEN 'anon-' || item.id ELSE subject END,
      password_hash = NULL, anonymized_at = now(), anonymized_kinds = anonymized_kinds || item.todo
      WHERE id = item.id;
    -- A pessoa não volta: sobras de acesso saem junto, qualquer que seja o dado marcado.
    DELETE FROM pmo.sessions WHERE user_id = item.id;
    DELETE FROM pmo.user_groups WHERE user_id = item.id;
    DELETE FROM pmo.notification_preferences WHERE user_id = item.id;
    DELETE FROM pmo.approver_substitutes WHERE item.id IN (approver_user_id, substitute_user_id);
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'user', 'item_id', item.id::text, 'rule_days', cfg.user_days::text,
        'data', array_to_string(item.todo, ',')));
    total := total + 1;
  END LOOP;

  PERFORM set_config('pmo.anonymizing', '', true);
  RETURN total;
END;
$$;
