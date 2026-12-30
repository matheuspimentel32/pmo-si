-- Volta da 0025: quem aguardava aceite volta a Em andamento, e o pedido de aceite é encerrado.
UPDATE pmo.project_requests SET status = 'closed', decided_by = requested_by WHERE kind = 'acceptance' AND status = 'pending';
UPDATE pmo.projects SET status = 'in_progress', updated_at = now() WHERE status = 'pending_acceptance';
CREATE OR REPLACE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',            'pending_approval'),
       ('draft',            'cancelled'),
       ('pending_approval', 'draft'),        -- nova: devolvido para correção ou retirado
       ('pending_approval', 'in_progress'),
       ('pending_approval', 'rejected'),
       ('pending_approval', 'cancelled'),
       ('in_progress',      'paused'),
       ('in_progress',      'blocked'),
       ('in_progress',      'done'),
       ('in_progress',      'cancelled'),
       ('paused',           'in_progress'),
       ('paused',           'cancelled'),
       ('blocked',          'in_progress'),
       ('blocked',          'cancelled'),
       ('done',             'in_progress')) THEN  -- nova: reaberto
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;
ALTER TABLE pmo.projects DROP CONSTRAINT projects_baseline_after_approval;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_baseline_after_approval
  CHECK (status NOT IN ('in_progress', 'paused', 'blocked', 'done') OR baseline_due_date IS NOT NULL);
ALTER TABLE pmo.projects DROP CONSTRAINT projects_status_check;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_status_check
  CHECK (status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked', 'done', 'rejected', 'cancelled'));
