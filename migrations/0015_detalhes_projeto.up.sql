-- Migração 0015: detalhes do projeto e textos antes e depois da edição (plano F6, 6.1 e 6.2).

-- Uma linha por seção respondida. Sem linha = não informado.
CREATE TABLE pmo.project_details (
  project_id     bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  section        text NOT NULL CHECK (section IN ('scope', 'architecture', 'suppliers', 'data', 'authentication',
                                                  'audit', 'backup', 'continuity', 'risks')),
  content        text NOT NULL DEFAULT '' CHECK (char_length(content) <= 4000),
  not_applicable boolean NOT NULL DEFAULT false,
  updated_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, section),
  CONSTRAINT project_details_text_or_na CHECK (NOT not_applicable OR content = '')
);
CREATE TRIGGER project_details_no_delete
  BEFORE DELETE ON pmo.project_details
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_details_no_truncate
  BEFORE TRUNCATE ON pmo.project_details
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Textos longos não cabem no detalhe do histórico (4000 bytes): ficam aqui, ligados à linha dele.
CREATE TABLE pmo.project_text_changes (
  history_id bigint NOT NULL REFERENCES pmo.project_history(id) ON DELETE RESTRICT,
  field      text NOT NULL CHECK (field ~ '^[a-z]+$' AND char_length(field) <= 30),
  old_text   text NOT NULL CHECK (char_length(old_text) <= 4000),
  new_text   text NOT NULL CHECK (char_length(new_text) <= 4000),
  old_na     boolean NOT NULL DEFAULT false,
  new_na     boolean NOT NULL DEFAULT false,
  PRIMARY KEY (history_id, field)
);
CREATE TRIGGER project_text_changes_immutable
  BEFORE UPDATE OR DELETE ON pmo.project_text_changes
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_text_changes_no_truncate
  BEFORE TRUNCATE ON pmo.project_text_changes
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, INSERT, UPDATE ON pmo.project_details      TO pmo_app;  -- sem DELETE
GRANT SELECT, INSERT         ON pmo.project_text_changes TO pmo_app;
