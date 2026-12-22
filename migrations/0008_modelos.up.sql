-- Migração 0008: modelos de projeto, conjuntos padrão de etapas (plano F2.4).

CREATE TABLE pmo.project_templates (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  stages     text[] NOT NULL CHECK (cardinality(stages) BETWEEN 1 AND 50 AND array_position(stages, NULL) IS NULL),
  active     boolean NOT NULL DEFAULT true,
  version    integer NOT NULL DEFAULT 1 CHECK (version > 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX project_templates_name_uq ON pmo.project_templates (lower(name));

CREATE TRIGGER project_templates_no_delete
  BEFORE DELETE ON pmo.project_templates
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_templates_no_truncate
  BEFORE TRUNCATE ON pmo.project_templates
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

INSERT INTO pmo.project_templates (name, stages) VALUES
  ('Implantação de ferramenta', ARRAY['Levantamento', 'Escolha da solução', 'Piloto', 'Implantação', 'Treinamento', 'Encerramento']),
  ('Política ou norma',         ARRAY['Rascunho', 'Revisão das áreas', 'Aprovação', 'Publicação', 'Divulgação']),
  ('Revisão ou auditoria',      ARRAY['Planejamento', 'Coleta de evidências', 'Análise', 'Plano de ação', 'Acompanhamento']);

GRANT SELECT, INSERT, UPDATE ON pmo.project_templates TO pmo_app;  -- sem DELETE: modelo é desativado
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
