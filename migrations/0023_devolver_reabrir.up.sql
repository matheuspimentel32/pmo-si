-- Migração 0023: devolver ou retirar um pedido e reabrir projeto concluído (plano F10).
-- Só troca a função das transições de status; nenhuma tabela e nenhum dado mudam.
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
