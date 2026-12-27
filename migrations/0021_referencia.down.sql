-- Volta da 0021. Perde as referências fora do formato do Jira (SEC-123). O endereço do Jira volta vazio.
ALTER TABLE pmo.projects   DROP CONSTRAINT projects_reference_text;
ALTER TABLE pmo.projects   RENAME COLUMN reference TO jira_key;
UPDATE pmo.projects   SET jira_key = NULL WHERE jira_key !~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$';
ALTER TABLE pmo.projects   ADD CONSTRAINT projects_jira_key_format
  CHECK (jira_key ~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$');
ALTER TABLE pmo.activities DROP CONSTRAINT activities_reference_text;
ALTER TABLE pmo.activities RENAME COLUMN reference TO jira_key;
UPDATE pmo.activities SET jira_key = NULL WHERE jira_key !~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$';
ALTER TABLE pmo.activities ADD CONSTRAINT activities_jira_key_format
  CHECK (jira_key ~ '^[A-Z][A-Z0-9_]{1,19}-[1-9][0-9]{0,9}$');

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
