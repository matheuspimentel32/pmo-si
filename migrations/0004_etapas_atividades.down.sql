-- Volta da 0004. Apaga etapas e atividades (só PMO_ENV=test).
-- O histórico do projeto fica; os gatilhos saem com as tabelas.
DROP TABLE pmo.activities;
DROP TABLE pmo.stages;
DROP FUNCTION pmo.guard_plan_update();
