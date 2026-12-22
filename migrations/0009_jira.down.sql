-- Volta da 0009. Apaga as chaves do Jira e o endereço (só PMO_ENV=test).
DROP TABLE pmo.jira_settings;
ALTER TABLE pmo.activities DROP COLUMN jira_key;
ALTER TABLE pmo.projects   DROP COLUMN jira_key;
