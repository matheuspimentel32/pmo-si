-- Migração 0012: excluir usuário apaga nome, e-mail e login; a retenção por prazo deixa de existir
-- (plano F4.2, decisão do dono em 2026-12-22). Os logs e o histórico ficam, ligados só ao número.
-- Substitui a parte de retenção da 0010 e a 0011 inteira, que ficam no repositório porque podem já ter sido aplicadas.

-- 1. Sai a retenção por prazo ----------------------------------------------------------------

DROP FUNCTION pmo.anonymize_due();
DROP TABLE pmo.retention_settings;
ALTER TABLE pmo.projects DROP COLUMN anonymized_kinds, DROP COLUMN anonymized_at;

-- O histórico volta a não ter exceção nenhuma: ninguém altera, nem o sistema (0003, 0004 e 0006).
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

DELETE FROM pmo.role_permissions WHERE permission_code = 'admin.retention.manage';
DELETE FROM pmo.permissions      WHERE code = 'admin.retention.manage';

ALTER TABLE pmo.siem_settings DROP CONSTRAINT siem_settings_categories_check;
UPDATE pmo.siem_settings SET categories = array_remove(categories, 'retention');
ALTER TABLE pmo.siem_settings
  ALTER COLUMN categories SET DEFAULT ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin'],
  ADD CONSTRAINT siem_settings_categories_check
    CHECK (categories <@ ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin']);

-- 2. Usuário excluído --------------------------------------------------------------------------

-- A linha fica porque os logs apontam para ela, mas sem nenhum dado da pessoa.
ALTER TABLE pmo.users DROP COLUMN anonymized_kinds;
ALTER TABLE pmo.users DROP CONSTRAINT users_anonymized_inactive;
ALTER TABLE pmo.users RENAME COLUMN anonymized_at TO deleted_at;
UPDATE pmo.users SET subject = 'excluido-' || id, display_name = 'Usuário excluído ' || id,
  email = 'excluido-' || id || '@excluido.invalid', password_hash = NULL WHERE deleted_at IS NOT NULL;
ALTER TABLE pmo.users ADD CONSTRAINT users_deleted_no_access
  CHECK (deleted_at IS NULL OR (NOT active AND password_hash IS NULL AND NOT is_break_glass));

GRANT DELETE ON pmo.notification_preferences TO pmo_app;
