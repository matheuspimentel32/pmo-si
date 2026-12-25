-- Migração 0017: comentários do projeto (plano F7.2).
CREATE TABLE pmo.project_comments (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id  bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  author_id   bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  break_glass boolean NOT NULL DEFAULT false,
  body        text NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  removed_at  timestamptz NULL,
  removed_by  bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  -- Ou está no ar, com texto, ou foi removido, sem texto.
  CONSTRAINT project_comments_state CHECK (
    (body IS NOT NULL AND removed_at IS NULL AND removed_by IS NULL) OR
    (body IS NULL AND removed_at IS NOT NULL AND removed_by IS NOT NULL))
);
CREATE INDEX project_comments_project_idx ON pmo.project_comments (project_id, id);

-- A única mudança aceita é remover, uma vez. Editar o texto é recusado.
CREATE FUNCTION pmo.only_remove_comment() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.removed_at IS NOT NULL OR NEW.removed_at IS NULL
     OR (NEW.id, NEW.project_id, NEW.author_id, NEW.break_glass, NEW.created_at)
        IS DISTINCT FROM (OLD.id, OLD.project_id, OLD.author_id, OLD.break_glass, OLD.created_at) THEN
    RAISE EXCEPTION 'comentário só pode ser removido' USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER project_comments_only_remove
  BEFORE UPDATE ON pmo.project_comments
  FOR EACH ROW EXECUTE FUNCTION pmo.only_remove_comment();
CREATE TRIGGER project_comments_no_delete
  BEFORE DELETE ON pmo.project_comments
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_comments_no_truncate
  BEFORE TRUNCATE ON pmo.project_comments
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, INSERT ON pmo.project_comments TO pmo_app;
GRANT UPDATE (body, removed_at, removed_by) ON pmo.project_comments TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
