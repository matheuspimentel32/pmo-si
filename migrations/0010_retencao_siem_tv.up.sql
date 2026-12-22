-- Migração 0010: retenção com anonimização, fila simulada do SIEM e trava do modo TV
-- (plano F4.1, decisões do dono no G0).

-- 1. Modo TV: a sessão travada só abre o painel; sair pede a senha -------------------

ALTER TABLE pmo.sessions ADD COLUMN tv_only boolean NOT NULL DEFAULT false;

-- 2. Retenção --------------------------------------------------------------------------

-- Vazio = nunca (padrão): nada é anonimizado até o administrador escolher um prazo.
CREATE TABLE pmo.retention_settings (
  id           boolean PRIMARY KEY DEFAULT true CHECK (id),
  user_days    integer NULL CHECK (user_days BETWEEN 1 AND 3650),
  project_days integer NULL CHECK (project_days BETWEEN 1 AND 3650),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  updated_by   bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE TRIGGER retention_settings_no_delete
  BEFORE DELETE ON pmo.retention_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER retention_settings_no_truncate
  BEFORE TRUNCATE ON pmo.retention_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
INSERT INTO pmo.retention_settings DEFAULT VALUES;

ALTER TABLE pmo.users    ADD COLUMN anonymized_at timestamptz NULL;
ALTER TABLE pmo.projects ADD COLUMN anonymized_at timestamptz NULL;
ALTER TABLE pmo.users ADD CONSTRAINT users_anonymized_inactive CHECK (anonymized_at IS NULL OR NOT active);

-- Verdadeiro só dentro de pmo.anonymize_due(): exige a marca da transação E o dono das tabelas.
-- A aplicação (pmo_app) consegue criar a marca, mas nunca é o dono.
CREATE FUNCTION pmo.is_anonymizing() RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT coalesce(current_setting('pmo.anonymizing', true), '') = 'on'
     AND current_user = (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = 'pmo.projects'::regclass)
$$;

-- O histórico continua imutável; a anonimização só troca motivo e detalhe.
CREATE FUNCTION pmo.guard_history_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'UPDATE' AND pmo.is_anonymizing()
     AND (NEW.id, NEW.project_id, NEW.occurred_at, NEW.actor_user_id, NEW.break_glass, NEW.action)
       = (OLD.id, OLD.project_id, OLD.occurred_at, OLD.actor_user_id, OLD.break_glass, OLD.action)
     AND NEW.from_status IS NOT DISTINCT FROM OLD.from_status
     AND NEW.to_status   IS NOT DISTINCT FROM OLD.to_status THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'operação % não permitida em %', TG_OP, TG_TABLE_NAME
    USING ERRCODE = 'insufficient_privilege';
END;
$$;
DROP TRIGGER project_history_immutable ON pmo.project_history;
CREATE TRIGGER project_history_immutable
  BEFORE UPDATE OR DELETE ON pmo.project_history
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_history_change();

-- Mesmas regras da 0004 e da 0006, com a exceção da anonimização.
CREATE OR REPLACE FUNCTION pmo.guard_plan_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (OLD.removed_at IS NOT NULL AND NOT pmo.is_anonymizing())
     OR NEW.project_id IS DISTINCT FROM OLD.project_id
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'item removido, projeto e data de criação não mudam em %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;
CREATE OR REPLACE FUNCTION pmo.guard_dependency_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (OLD.removed_at IS NOT NULL AND NOT pmo.is_anonymizing())
     OR NEW.activity_id IS DISTINCT FROM OLD.activity_id
     OR NEW.kind IS DISTINCT FROM OLD.kind
     OR NEW.blocking_activity_id IS DISTINCT FROM OLD.blocking_activity_id
     OR NEW.blocking_project_id IS DISTINCT FROM OLD.blocking_project_id
     OR (NEW.external_party IS DISTINCT FROM OLD.external_party AND NOT pmo.is_anonymizing())
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'dependência removida ou lados da dependência não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

-- Anonimiza o que passou do prazo configurado. Não recebe parâmetro: a aplicação não escolhe o alvo.
-- Cada item gera um evento "anonimizado automaticamente pelo sistema", na mesma transação.
CREATE FUNCTION pmo.anonymize_due() RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pmo, pg_temp AS $$
DECLARE
  cfg   pmo.retention_settings%ROWTYPE;
  item  bigint;
  total integer := 0;
BEGIN
  SELECT * INTO cfg FROM pmo.retention_settings WHERE id FOR UPDATE;
  PERFORM set_config('pmo.anonymizing', 'on', true);

  -- Projeto arquivado há mais de N dias: textos livres saem; datas, status, pesos e ids ficam.
  FOR item IN SELECT p.id FROM pmo.projects p
      WHERE cfg.project_days IS NOT NULL AND p.archived AND p.anonymized_at IS NULL
        AND p.updated_at <= now() - make_interval(days => cfg.project_days)
      ORDER BY p.id LIMIT 100 FOR UPDATE LOOP
    UPDATE pmo.projects SET title = 'Projeto anonimizado ' || item, objective = 'Anonimizado', jira_key = NULL,
      anonymized_at = now() WHERE id = item;
    UPDATE pmo.stages SET name = 'Etapa ' || position WHERE project_id = item;
    UPDATE pmo.dependencies d SET external_party = CASE WHEN d.kind = 'external' THEN 'Anonimizado' END, note = NULL
      FROM pmo.activities a WHERE a.id = d.activity_id AND a.project_id = item;
    UPDATE pmo.activities SET title = 'Atividade ' || id, jira_key = NULL WHERE project_id = item;
    UPDATE pmo.project_history SET reason = CASE WHEN reason IS NOT NULL THEN 'Anonimizado' END,
      detail = detail - ARRAY['item', 'from_title', 'to_title', 'from_stage', 'to_stage', 'to_dependency', 'from_jira', 'to_jira']
      WHERE project_id = item;
    -- Outros projetos que esperavam por este guardam o título dele no próprio histórico.
    UPDATE pmo.project_history h SET detail = h.detail - 'to_dependency'
      FROM pmo.dependencies d LEFT JOIN pmo.activities ba ON ba.id = d.blocking_activity_id
      WHERE h.detail->>'dependency_id' = d.id::text AND item IN (d.blocking_project_id, ba.project_id);
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'project', 'item_id', item::text, 'rule_days', cfg.project_days::text));
    total := total + 1;
  END LOOP;

  -- Pessoa desativada há mais de N dias e sem projeto em aberto.
  FOR item IN SELECT u.id FROM pmo.users u
      WHERE cfg.user_days IS NOT NULL AND NOT u.active AND NOT u.is_break_glass AND u.anonymized_at IS NULL
        AND u.updated_at <= now() - make_interval(days => cfg.user_days)
        AND NOT EXISTS (SELECT 1 FROM pmo.projects p WHERE u.id IN (p.requester_user_id, p.owner_user_id, p.approver_user_id)
                          AND p.status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked'))
        AND NOT EXISTS (SELECT 1 FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
                         WHERE a.assignee_user_id = u.id AND a.removed_at IS NULL AND a.status <> 'done'
                           AND p.status IN ('in_progress', 'paused', 'blocked'))
      ORDER BY u.id LIMIT 100 FOR UPDATE LOOP
    UPDATE pmo.users SET subject = 'anon-' || item, display_name = 'Pessoa anonimizada ' || item,
      email = 'anon-' || item || '@anonimizado.invalid', password_hash = NULL, anonymized_at = now() WHERE id = item;
    DELETE FROM pmo.sessions WHERE user_id = item;
    DELETE FROM pmo.user_groups WHERE user_id = item;
    DELETE FROM pmo.notification_preferences WHERE user_id = item;
    DELETE FROM pmo.approver_substitutes WHERE item IN (approver_user_id, substitute_user_id);
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'user', 'item_id', item::text, 'rule_days', cfg.user_days::text));
    total := total + 1;
  END LOOP;

  PERFORM set_config('pmo.anonymizing', '', true);
  RETURN total;
END;
$$;
REVOKE EXECUTE ON FUNCTION pmo.anonymize_due() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION pmo.anonymize_due() TO pmo_app;

-- 3. SIEM em modo simulação: a fila é visível e nada sai -------------------------------

CREATE TABLE pmo.siem_settings (
  id            boolean PRIMARY KEY DEFAULT true CHECK (id),
  enabled       boolean NOT NULL DEFAULT false,
  format        text NOT NULL DEFAULT 'json' CHECK (format IN ('json', 'syslog')),
  categories    text[] NOT NULL DEFAULT ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'retention', 'admin']
                  CHECK (categories <@ ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'retention', 'admin']),
  last_event_id bigint NOT NULL DEFAULT 0 CHECK (last_event_id >= 0),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  updated_by    bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE TRIGGER siem_settings_no_delete
  BEFORE DELETE ON pmo.siem_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER siem_settings_no_truncate
  BEFORE TRUNCATE ON pmo.siem_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
INSERT INTO pmo.siem_settings DEFAULT VALUES;

CREATE TABLE pmo.siem_queue (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  event_id   bigint NOT NULL UNIQUE REFERENCES pmo.security_events(id) ON DELETE RESTRICT,
  format     text NOT NULL CHECK (format IN ('json', 'syslog')),
  payload    text NOT NULL CHECK (char_length(payload) BETWEEN 1 AND 8000),
  status     text NOT NULL DEFAULT 'simulated' CHECK (status = 'simulated'),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER siem_queue_immutable
  BEFORE UPDATE OR DELETE ON pmo.siem_queue
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER siem_queue_no_truncate
  BEFORE TRUNCATE ON pmo.siem_queue
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, UPDATE ON pmo.retention_settings, pmo.siem_settings TO pmo_app;
GRANT SELECT, INSERT ON pmo.siem_queue TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
