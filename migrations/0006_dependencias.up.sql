-- Migração 0006: dependências entre atividades (plano F2.2).

CREATE TABLE pmo.dependencies (
  id                   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  activity_id          bigint NOT NULL REFERENCES pmo.activities(id) ON DELETE RESTRICT,
  kind                 text NOT NULL CHECK (kind IN ('activity', 'project', 'external')),
  blocking_activity_id bigint NULL REFERENCES pmo.activities(id) ON DELETE RESTRICT,
  blocking_project_id  bigint NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  external_party       text NULL CHECK (char_length(external_party) BETWEEN 1 AND 100),
  note                 text NULL CHECK (char_length(note) BETWEEN 1 AND 500),
  resolved_at          timestamptz NULL,   -- só a externa é resolvida à mão (D2 = A)
  removed_at           timestamptz NULL,
  version              integer NOT NULL DEFAULT 1 CHECK (version > 0),
  created_at           timestamptz NOT NULL DEFAULT now(),
  updated_at           timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT dependencies_target CHECK (
    (kind = 'activity' AND blocking_activity_id IS NOT NULL AND blocking_project_id IS NULL AND external_party IS NULL) OR
    (kind = 'project'  AND blocking_project_id IS NOT NULL AND blocking_activity_id IS NULL AND external_party IS NULL) OR
    (kind = 'external' AND external_party IS NOT NULL AND blocking_activity_id IS NULL AND blocking_project_id IS NULL)),
  CONSTRAINT dependencies_not_self CHECK (blocking_activity_id <> activity_id),
  CONSTRAINT dependencies_resolved_external CHECK (resolved_at IS NULL OR kind = 'external')
);
CREATE INDEX dependencies_activity_idx ON pmo.dependencies (activity_id) WHERE removed_at IS NULL;
-- A mesma dependência não entra duas vezes; os índices também servem para achar quem espera por um item.
CREATE UNIQUE INDEX dependencies_activity_key ON pmo.dependencies (blocking_activity_id, activity_id)
  WHERE removed_at IS NULL AND kind = 'activity';
CREATE UNIQUE INDEX dependencies_project_key ON pmo.dependencies (blocking_project_id, activity_id)
  WHERE removed_at IS NULL AND kind = 'project';

-- Removida não muda mais; os dois lados da dependência nunca mudam.
CREATE FUNCTION pmo.guard_dependency_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.removed_at IS NOT NULL
     OR NEW.activity_id IS DISTINCT FROM OLD.activity_id
     OR NEW.kind IS DISTINCT FROM OLD.kind
     OR NEW.blocking_activity_id IS DISTINCT FROM OLD.blocking_activity_id
     OR NEW.blocking_project_id IS DISTINCT FROM OLD.blocking_project_id
     OR NEW.external_party IS DISTINCT FROM OLD.external_party
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'dependência removida ou lados da dependência não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TRIGGER dependencies_guard_update
  BEFORE UPDATE ON pmo.dependencies
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_dependency_update();
CREATE TRIGGER dependencies_no_delete
  BEFORE DELETE ON pmo.dependencies
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER dependencies_no_truncate
  BEFORE TRUNCATE ON pmo.dependencies
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, INSERT, UPDATE ON pmo.dependencies TO pmo_app;  -- sem DELETE
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
