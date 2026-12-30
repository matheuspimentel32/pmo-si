-- Migração 0025: situação "Aguardando aceite" (plano F14). Projetos já concluídos não mudam.
ALTER TABLE pmo.projects DROP CONSTRAINT projects_status_check;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_status_check
  CHECK (status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked', 'pending_acceptance',
                    'done', 'rejected', 'cancelled'));
ALTER TABLE pmo.projects DROP CONSTRAINT projects_baseline_after_approval;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_baseline_after_approval
  CHECK (status NOT IN ('in_progress', 'paused', 'blocked', 'pending_acceptance', 'done') OR baseline_due_date IS NOT NULL);
CREATE OR REPLACE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  -- Concluir exige o aceite aprovado na mesma transação.
  IF NEW.status = 'done' AND NOT EXISTS (SELECT 1 FROM pmo.project_requests r WHERE r.project_id = NEW.id
       AND r.kind = 'acceptance' AND r.status = 'approved' AND r.decided_at = now()) THEN
    RAISE EXCEPTION 'concluir o projeto exige o aceite da entrega' USING ERRCODE = 'check_violation';
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',              'pending_approval'),
       ('draft',              'cancelled'),
       ('pending_approval',   'draft'),
       ('pending_approval',   'in_progress'),
       ('pending_approval',   'rejected'),
       ('pending_approval',   'cancelled'),
       ('in_progress',        'paused'),
       ('in_progress',        'blocked'),
       ('in_progress',        'pending_acceptance'),  -- nova: enviado para aceite (sai in_progress -> done)
       ('in_progress',        'cancelled'),
       ('paused',             'in_progress'),
       ('paused',             'cancelled'),
       ('blocked',            'in_progress'),
       ('blocked',            'cancelled'),
       ('pending_acceptance', 'done'),                -- nova: aceito
       ('pending_acceptance', 'in_progress'),         -- nova: devolvido ou retirado
       ('done',               'in_progress')) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;
