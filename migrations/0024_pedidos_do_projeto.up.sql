-- Migração 0024: pedidos sobre projeto aprovado: alteração de prazo e aceite da entrega (plano F14).
CREATE TABLE pmo.project_requests (
  id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id            bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  kind                  text NOT NULL CHECK (kind IN ('due', 'acceptance')),
  status                text NOT NULL DEFAULT 'pending'
                          CHECK (status IN ('pending', 'approved', 'refused', 'withdrawn', 'closed')),
  requested_by          bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  requested_break_glass boolean NOT NULL DEFAULT false,
  requested_at          timestamptz NOT NULL DEFAULT now(),
  extra_approver_id     bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,  -- outra pessoa indicada
  reason                text NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
  current_due           date NULL,
  proposed_due          date NULL,
  open_activities       integer NULL CHECK (open_activities >= 0),
  decided_by            bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  decided_break_glass   boolean NOT NULL DEFAULT false,
  as_substitute         boolean NOT NULL DEFAULT false,
  decided_at            timestamptz NULL,
  decision_reason       text NULL CHECK (char_length(decision_reason) BETWEEN 1 AND 1000),
  CONSTRAINT project_requests_due CHECK (kind <> 'due' OR (reason IS NOT NULL AND open_activities IS NULL
    AND current_due IS NOT NULL AND proposed_due IS NOT NULL AND proposed_due <> current_due)),
  CONSTRAINT project_requests_acceptance CHECK (kind <> 'acceptance' OR (open_activities IS NOT NULL
    AND current_due IS NULL AND proposed_due IS NULL AND (open_activities = 0 OR reason IS NOT NULL))),
  CONSTRAINT project_requests_extra CHECK (extra_approver_id <> requested_by),
  CONSTRAINT project_requests_closed CHECK ((status = 'pending') = (decided_at IS NULL)
    AND (status = 'pending') = (decided_by IS NULL)),
  CONSTRAINT project_requests_decision CHECK (status NOT IN ('approved', 'refused') OR decision_reason IS NOT NULL),
  -- Quem pede não decide, nem a root; só quem pediu retira.
  CONSTRAINT project_requests_sod CHECK (status NOT IN ('approved', 'refused') OR decided_by <> requested_by),
  CONSTRAINT project_requests_withdraw CHECK (status <> 'withdrawn' OR decided_by = requested_by)
);
CREATE UNIQUE INDEX project_requests_one_pending ON pmo.project_requests (project_id, kind) WHERE status = 'pending';
CREATE INDEX project_requests_project_idx ON pmo.project_requests (project_id, id);
CREATE INDEX project_requests_extra_idx ON pmo.project_requests (extra_approver_id) WHERE status = 'pending';

CREATE FUNCTION pmo.guard_project_request() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'pending' THEN
      RAISE EXCEPTION 'o pedido nasce pendente' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF OLD.status <> 'pending' OR NEW.status = 'pending'
     OR (NEW.id, NEW.project_id, NEW.kind, NEW.requested_by, NEW.requested_break_glass, NEW.requested_at)
        IS DISTINCT FROM (OLD.id, OLD.project_id, OLD.kind, OLD.requested_by, OLD.requested_break_glass, OLD.requested_at)
     OR (NEW.extra_approver_id, NEW.reason, NEW.current_due, NEW.proposed_due, NEW.open_activities)
        IS DISTINCT FROM (OLD.extra_approver_id, OLD.reason, OLD.current_due, OLD.proposed_due, OLD.open_activities) THEN
    RAISE EXCEPTION 'pedido decidido não muda, e o conteúdo do pedido também não' USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.status IN ('approved', 'refused')
     AND NEW.decided_by = (SELECT owner_user_id FROM pmo.projects WHERE id = NEW.project_id) THEN
    RAISE EXCEPTION 'o responsável pelo projeto não decide o pedido' USING ERRCODE = 'insufficient_privilege';
  END IF;
  NEW.decided_at := now();
  RETURN NEW;
END;
$$;
CREATE TRIGGER project_requests_guard BEFORE INSERT OR UPDATE ON pmo.project_requests
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_project_request();
CREATE TRIGGER project_requests_no_delete BEFORE DELETE ON pmo.project_requests
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_requests_no_truncate BEFORE TRUNCATE ON pmo.project_requests
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Depois da aprovação, o prazo só muda na mesma transação que aprova o pedido.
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
  IF OLD.baseline_due_date IS NOT NULL AND NEW.due_date IS DISTINCT FROM OLD.due_date
     AND NOT EXISTS (SELECT 1 FROM pmo.project_requests r WHERE r.project_id = NEW.id AND r.kind = 'due'
       AND r.status = 'approved' AND r.decided_at = now() AND r.current_due = OLD.due_date AND r.proposed_due = NEW.due_date) THEN
    RAISE EXCEPTION 'o prazo de projeto aprovado só muda com pedido aprovado' USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

GRANT SELECT, INSERT, UPDATE ON pmo.project_requests TO pmo_app;  -- sem DELETE
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
