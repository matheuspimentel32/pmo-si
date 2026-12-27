-- Migração 0021: "Referência" em texto livre no lugar da chave do Jira (plano F8, item 8.5).
-- As chaves gravadas continuam, como texto. Sai o endereço do Jira: referência que é endereço https vira link.
ALTER TABLE pmo.projects   DROP CONSTRAINT projects_jira_key_format;
ALTER TABLE pmo.projects   RENAME COLUMN jira_key TO reference;
ALTER TABLE pmo.projects   ADD CONSTRAINT projects_reference_text
  CHECK (char_length(reference) BETWEEN 1 AND 200 AND reference !~ '[[:cntrl:]]');
ALTER TABLE pmo.activities DROP CONSTRAINT activities_jira_key_format;
ALTER TABLE pmo.activities RENAME COLUMN jira_key TO reference;
ALTER TABLE pmo.activities ADD CONSTRAINT activities_reference_text
  CHECK (char_length(reference) BETWEEN 1 AND 200 AND reference !~ '[[:cntrl:]]');
DROP TABLE pmo.jira_settings;
