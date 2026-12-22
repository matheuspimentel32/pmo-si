-- Migração 0004: etapas e atividades (plano G3-0004, funcionalidade 1.4).

-- Remover é marcar (D3 = A). Linha removida não muda mais; projeto e criação nunca mudam.
CREATE FUNCTION pmo.guard_plan_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.removed_at IS NOT NULL
     OR NEW.project_id IS DISTINCT FROM OLD.project_id
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'item removido, projeto e data de criação não mudam em %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

-- Etapas ------------------------------------------------------------------

CREATE TABLE pmo.stages (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  position   integer NOT NULL CHECK (position > 0),
  version    integer NOT NULL DEFAULT 1 CHECK (version > 0),
  removed_at timestamptz NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Alvo da chave composta das atividades.
  CONSTRAINT stages_id_project_key UNIQUE (id, project_id)
);
CREATE INDEX stages_project_idx ON pmo.stages (project_id, position) WHERE removed_at IS NULL;

-- Atividades --------------------------------------------------------------

CREATE TABLE pmo.activities (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id       bigint NOT NULL,
  stage_id         bigint NOT NULL,
  title            text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
  assignee_user_id bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  due_date         date NOT NULL,
  status           text NOT NULL DEFAULT 'todo'
                     CHECK (status IN ('todo', 'in_progress', 'blocked', 'done')),
  weight           integer NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 100),
  version          integer NOT NULL DEFAULT 1 CHECK (version > 0),
  removed_at       timestamptz NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  -- A etapa é sempre do mesmo projeto da atividade.
  CONSTRAINT activities_stage_same_project
    FOREIGN KEY (stage_id, project_id) REFERENCES pmo.stages (id, project_id) ON DELETE RESTRICT
);
CREATE INDEX activities_project_idx  ON pmo.activities (project_id, stage_id, due_date) WHERE removed_at IS NULL;
CREATE INDEX activities_assignee_idx ON pmo.activities (assignee_user_id, due_date) WHERE removed_at IS NULL;

-- Gatilhos ----------------------------------------------------------------

CREATE TRIGGER stages_guard_update
  BEFORE UPDATE ON pmo.stages
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_plan_update();
CREATE TRIGGER stages_no_delete
  BEFORE DELETE ON pmo.stages
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER stages_no_truncate
  BEFORE TRUNCATE ON pmo.stages
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER activities_guard_update
  BEFORE UPDATE ON pmo.activities
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_plan_update();
CREATE TRIGGER activities_no_delete
  BEFORE DELETE ON pmo.activities
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER activities_no_truncate
  BEFORE TRUNCATE ON pmo.activities
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Permissões da aplicação (mínimo necessário): sem DELETE nem TRUNCATE ------

GRANT SELECT, INSERT, UPDATE ON pmo.stages, pmo.activities TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
