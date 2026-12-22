-- Volta da 0003. Apaga projetos, histórico e substitutos (só PMO_ENV=test).
-- Os gatilhos saem com as tabelas; refuse_change é da 0001 e fica.
DROP TABLE pmo.project_history;
DROP TABLE pmo.projects;
DROP TABLE pmo.approver_substitutes;
DROP FUNCTION pmo.guard_project_update();
DROP FUNCTION pmo.check_project_transition();
