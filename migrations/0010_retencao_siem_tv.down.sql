-- Volta da 0010 (só PMO_ENV=test). O que já foi anonimizado não volta: o texto original não existe mais.
DROP TABLE pmo.siem_queue;
DROP TABLE pmo.siem_settings;
DROP FUNCTION pmo.anonymize_due();

-- Travas como na 0003, na 0004 e na 0006.
DROP TRIGGER project_history_immutable ON pmo.project_history;
CREATE TRIGGER project_history_immutable
  BEFORE UPDATE OR DELETE ON pmo.project_history
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
DROP FUNCTION pmo.guard_history_change();
CREATE OR REPLACE FUNCTION pmo.guard_plan_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.removed_at IS NOT NULL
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
  IF OLD.removed_at IS NOT NULL
     OR NEW.activity_id IS DISTINCT FROM OLD.activity_id
     OR NEW.kind IS DISTINCT FROM OLD.kind
     OR NEW.blocking_activity_id IS DISTINCT FROM OLD.blocking_activity_id
     OR NEW.blocking_project_id IS DISTINCT FROM OLD.blocking_project_id
     OR NEW.external_party IS DISTINCT FROM OLD.external_party
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'dependência removida ou lados da dependência não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;
DROP FUNCTION pmo.is_anonymizing();

ALTER TABLE pmo.users DROP CONSTRAINT users_anonymized_inactive;
ALTER TABLE pmo.projects DROP COLUMN anonymized_at;
ALTER TABLE pmo.users    DROP COLUMN anonymized_at;
DROP TABLE pmo.retention_settings;
ALTER TABLE pmo.sessions DROP COLUMN tv_only;
