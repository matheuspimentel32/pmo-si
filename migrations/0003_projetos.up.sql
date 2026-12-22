-- Migração 0003: projetos, histórico e substitutos (plano G3-0003, funcionalidade 1.2).

-- Funções de proteção -----------------------------------------------------

-- Ciclo de vida da spec §4. A 1.2 usa só parte; o resto já fica valendo para a 1.3.
CREATE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',            'pending_approval'),
       ('draft',            'cancelled'),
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
       ('blocked',          'cancelled')) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;

CREATE FUNCTION pmo.guard_project_update() RETURNS trigger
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

-- Projetos ----------------------------------------------------------------

CREATE TABLE pmo.projects (
  id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  title             text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
  objective         text NOT NULL CHECK (char_length(objective) BETWEEN 1 AND 4000),
  requester_user_id bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  owner_user_id     bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  approver_user_id  bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  due_date          date NOT NULL,
  baseline_due_date date NULL,
  status            text NOT NULL DEFAULT 'draft'
                      CHECK (status IN ('draft', 'pending_approval', 'in_progress', 'paused',
                                        'blocked', 'done', 'rejected', 'cancelled')),
  archived          boolean NOT NULL DEFAULT false,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  -- Separação de funções (spec §5, adendo do G0): aprovador indicado ≠ solicitante e ≠ responsável.
  CONSTRAINT projects_sod
    CHECK (approver_user_id <> requester_user_id AND approver_user_id <> owner_user_id),
  -- Linha de base: existe a partir da aprovação, nunca antes.
  CONSTRAINT projects_baseline_before_approval
    CHECK (status NOT IN ('draft', 'pending_approval', 'rejected') OR baseline_due_date IS NULL),
  CONSTRAINT projects_baseline_after_approval
    CHECK (status NOT IN ('in_progress', 'paused', 'blocked', 'done') OR baseline_due_date IS NOT NULL),
  -- Só projeto encerrado pode ser arquivado (spec §4).
  CONSTRAINT projects_archive_only_closed
    CHECK (NOT archived OR status IN ('done', 'rejected', 'cancelled'))
);

CREATE INDEX projects_status_idx    ON pmo.projects (status) WHERE NOT archived;
CREATE INDEX projects_requester_idx ON pmo.projects (requester_user_id);
CREATE INDEX projects_owner_idx     ON pmo.projects (owner_user_id);
CREATE INDEX projects_pending_idx   ON pmo.projects (approver_user_id) WHERE status = 'pending_approval';

CREATE TRIGGER projects_transition
  BEFORE UPDATE OF status ON pmo.projects
  FOR EACH ROW EXECUTE FUNCTION pmo.check_project_transition();
CREATE TRIGGER projects_guard_update
  BEFORE UPDATE ON pmo.projects
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_project_update();
CREATE TRIGGER projects_no_delete
  BEFORE DELETE ON pmo.projects
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER projects_no_truncate
  BEFORE TRUNCATE ON pmo.projects
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Histórico do projeto (imutável) -----------------------------------------

CREATE TABLE pmo.project_history (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id    bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  occurred_at   timestamptz NOT NULL DEFAULT now(),
  actor_user_id bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  break_glass   boolean NOT NULL DEFAULT false,
  action        text NOT NULL CHECK (action ~ '^[a-z]+(_[a-z]+)*$' AND char_length(action) <= 50),
  from_status   text NULL,
  to_status     text NULL,
  reason        text NULL CHECK (reason IS NULL OR char_length(reason) BETWEEN 1 AND 1000),
  detail        jsonb NOT NULL DEFAULT '{}'::jsonb
                  CHECK (jsonb_typeof(detail) = 'object' AND octet_length(detail::text) <= 4000)
);
CREATE INDEX project_history_project_idx ON pmo.project_history (project_id, occurred_at);

CREATE TRIGGER project_history_immutable
  BEFORE UPDATE OR DELETE ON pmo.project_history
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_history_no_truncate
  BEFORE TRUNCATE ON pmo.project_history
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Substitutos dos aprovadores (D1 = A) ------------------------------------

CREATE TABLE pmo.approver_substitutes (
  approver_user_id   bigint PRIMARY KEY REFERENCES pmo.users(id) ON DELETE RESTRICT,
  substitute_user_id bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  updated_at         timestamptz NOT NULL DEFAULT now(),
  updated_by         bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  CONSTRAINT approver_substitutes_distinct CHECK (approver_user_id <> substitute_user_id)
);
CREATE INDEX approver_substitutes_substitute_idx ON pmo.approver_substitutes (substitute_user_id);

-- Permissões da aplicação (mínimo necessário) -----------------------------

GRANT SELECT, INSERT, UPDATE         ON pmo.projects             TO pmo_app;  -- sem DELETE
GRANT SELECT, INSERT                 ON pmo.project_history      TO pmo_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON pmo.approver_substitutes TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
