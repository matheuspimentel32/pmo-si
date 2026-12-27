-- Volta da 0020. ATENÇÃO: perde as listas de acesso e REABRE os projetos restritos para quem tem project.view.
DROP TABLE pmo.project_access;
ALTER TABLE pmo.projects DROP COLUMN restricted;
