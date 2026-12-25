-- Migração 0016: evidência na conclusão da atividade (plano F6, 6.3).

CREATE TABLE pmo.activity_evidence (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  activity_id      bigint NOT NULL REFERENCES pmo.activities(id) ON DELETE RESTRICT,
  activity_version integer NOT NULL CHECK (activity_version > 0),  -- versão da atividade ao concluir
  comment          text NULL CHECK (char_length(comment) BETWEEN 1 AND 1000),
  file_name        text NULL CHECK (char_length(file_name) BETWEEN 1 AND 150),
  file_kind        text NULL CHECK (file_kind IN ('pdf', 'zip')),
  file_sha256      bytea NULL CHECK (octet_length(file_sha256) = 32),
  file_content     bytea NULL CHECK (octet_length(file_content) BETWEEN 1 AND 10485760),
  created_by       bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (activity_id, activity_version),
  CONSTRAINT activity_evidence_something CHECK (comment IS NOT NULL OR file_content IS NOT NULL),
  CONSTRAINT activity_evidence_whole_file
    CHECK (num_nulls(file_name, file_kind, file_sha256, file_content) IN (0, 4))
);
-- PDF e ZIP já são comprimidos: não gastar processador tentando de novo.
ALTER TABLE pmo.activity_evidence ALTER COLUMN file_content SET STORAGE EXTERNAL;

CREATE TRIGGER activity_evidence_immutable
  BEFORE UPDATE OR DELETE ON pmo.activity_evidence
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER activity_evidence_no_truncate
  BEFORE TRUNCATE ON pmo.activity_evidence
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Barreira no banco: ninguém conclui sem a evidência gravada na mesma versão.
CREATE FUNCTION pmo.require_evidence() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pmo.activity_evidence
                 WHERE activity_id = NEW.id AND activity_version = NEW.version) THEN
    RAISE EXCEPTION 'concluir a atividade exige evidência' USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER activities_require_evidence
  BEFORE UPDATE OF status ON pmo.activities
  FOR EACH ROW WHEN (NEW.status = 'done' AND OLD.status <> 'done')
  EXECUTE FUNCTION pmo.require_evidence();

GRANT SELECT, INSERT ON pmo.activity_evidence TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
