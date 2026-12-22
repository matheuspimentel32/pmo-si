-- Volta da 0012 (só PMO_ENV=test). O usuário excluído não volta: os dados não existem mais.
REVOKE DELETE ON pmo.notification_preferences FROM pmo_app;
ALTER TABLE pmo.users DROP CONSTRAINT users_deleted_no_access;
ALTER TABLE pmo.users RENAME COLUMN deleted_at TO anonymized_at;
ALTER TABLE pmo.users ADD CONSTRAINT users_anonymized_inactive CHECK (anonymized_at IS NULL OR NOT active);
ALTER TABLE pmo.users ADD COLUMN anonymized_kinds text[] NOT NULL DEFAULT '{}';
UPDATE pmo.users SET anonymized_kinds = ARRAY['person_email', 'person_login', 'person_name'] WHERE anonymized_at IS NOT NULL;

ALTER TABLE pmo.siem_settings DROP CONSTRAINT siem_settings_categories_check;
ALTER TABLE pmo.siem_settings
  ALTER COLUMN categories SET DEFAULT ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'retention', 'admin'],
  ADD CONSTRAINT siem_settings_categories_check
    CHECK (categories <@ ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'retention', 'admin']);

INSERT INTO pmo.permissions (code) VALUES ('admin.retention.manage');
INSERT INTO pmo.role_permissions (role_id, permission_code)
  SELECT id, 'admin.retention.manage' FROM pmo.roles WHERE code = 'admin';

-- Retenção como na 0010 e na 0011, desligada.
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
ALTER TABLE pmo.retention_settings ADD COLUMN data_kinds text[] NOT NULL DEFAULT '{}'
  CONSTRAINT retention_kinds_valid
  CHECK (data_kinds <@ ARRAY['person_name', 'person_email', 'person_login', 'external_party', 'free_text']);
ALTER TABLE pmo.retention_settings
  ADD CONSTRAINT retention_user_needs_kind
    CHECK (user_days IS NULL OR data_kinds && ARRAY['person_name', 'person_email', 'person_login']),
  ADD CONSTRAINT retention_project_needs_kind
    CHECK (project_days IS NULL OR data_kinds && ARRAY['external_party', 'free_text']);
GRANT SELECT, UPDATE ON pmo.retention_settings TO pmo_app;
ALTER TABLE pmo.projects ADD COLUMN anonymized_at timestamptz NULL;
ALTER TABLE pmo.projects ADD COLUMN anonymized_kinds text[] NOT NULL DEFAULT '{}';

CREATE FUNCTION pmo.is_anonymizing() RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT coalesce(current_setting('pmo.anonymizing', true), '') = 'on'
     AND current_user = (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = 'pmo.projects'::regclass)
$$;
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
CREATE FUNCTION pmo.anonymize_due() RETURNS integer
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
REVOKE EXECUTE ON FUNCTION pmo.anonymize_due() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION pmo.anonymize_due() TO pmo_app;
