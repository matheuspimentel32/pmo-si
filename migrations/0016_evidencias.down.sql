-- Volta da 0016. Perde todas as evidências, inclusive os arquivos.
DROP TRIGGER activities_require_evidence ON pmo.activities;
DROP FUNCTION pmo.require_evidence();
DROP TABLE pmo.activity_evidence;
