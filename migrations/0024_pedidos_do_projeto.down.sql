-- Volta da 0024: a função fica idêntica à da 0003. Os pedidos somem da tabela; o histórico do projeto fica.
CREATE OR REPLACE FUNCTION pmo.guard_project_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.requester_user_id IS DISTINCT FROM OLD.requester_user_id
     OR NEW.created_at     IS DISTINCT FROM OLD.created_at
     OR (OLD.baseline_due_date IS NOT NULL
         AND NEW.baseline_due_date IS DISTINCT FROM OLD.baseline_due_date) THEN
    RAISE EXCEPTION 'solicitante, data de criação e linha de base não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;
DROP TABLE pmo.project_requests;
DROP FUNCTION pmo.guard_project_request();
