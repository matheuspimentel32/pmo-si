-- Volta da 0018. Perde as respostas das perguntas de risco.
ALTER TABLE pmo.projects
  DROP CONSTRAINT projects_risk_all_or_none,
  DROP COLUMN risk_access, DROP COLUMN risk_vendor, DROP COLUMN risk_data;
