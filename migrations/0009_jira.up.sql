-- Migração 0009: chave do ticket do Jira, opcional, no projeto e na atividade (plano F3.4).
-- Só a chave é guardada. O link é montado com o endereço configurado na Administração.

ALTER TABLE pmo.projects   ADD COLUMN jira_key text NULL
  CONSTRAINT projects_jira_key_format   CHECK (jira_key ~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$');
ALTER TABLE pmo.activities ADD COLUMN jira_key text NULL
  CONSTRAINT activities_jira_key_format CHECK (jira_key ~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$');

CREATE TABLE pmo.jira_settings (
  id         boolean PRIMARY KEY DEFAULT true CHECK (id),
  base_url   text NULL CHECK (base_url ~ '^https://' AND char_length(base_url) <= 200),  -- vazio = sem link
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE TRIGGER jira_settings_no_delete
  BEFORE DELETE ON pmo.jira_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER jira_settings_no_truncate
  BEFORE TRUNCATE ON pmo.jira_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
INSERT INTO pmo.jira_settings DEFAULT VALUES;

GRANT SELECT, UPDATE ON pmo.jira_settings TO pmo_app;
