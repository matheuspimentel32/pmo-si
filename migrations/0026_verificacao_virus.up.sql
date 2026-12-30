-- Migração 0026: resultado da verificação de vírus das evidências (plano F14).
CREATE TABLE pmo.evidence_scans (
  evidence_id bigint PRIMARY KEY REFERENCES pmo.activity_evidence(id) ON DELETE RESTRICT,
  result      text NOT NULL CHECK (result IN ('clean', 'infected', 'unverifiable')),
  threat      text NULL CHECK (char_length(threat) BETWEEN 1 AND 200),   -- ameaça ou motivo; vazio = limpo
  engine      text NOT NULL CHECK (char_length(engine) BETWEEN 1 AND 200),  -- versão do ClamAV e das definições
  origin      text NOT NULL CHECK (origin IN ('upload', 'sweep')),
  scanned_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT evidence_scans_threat CHECK ((result = 'clean') = (threat IS NULL)),
  CONSTRAINT evidence_scans_upload_clean CHECK (origin = 'sweep' OR result = 'clean')
);
CREATE TRIGGER evidence_scans_immutable BEFORE UPDATE OR DELETE ON pmo.evidence_scans
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER evidence_scans_no_truncate BEFORE TRUNCATE ON pmo.evidence_scans
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Barreira no banco: arquivo novo só fica gravado com a verificação limpa na mesma transação.
CREATE FUNCTION pmo.require_clean_scan() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pmo.evidence_scans WHERE evidence_id = NEW.id AND result = 'clean') THEN
    RAISE EXCEPTION 'arquivo de evidência sem verificação de vírus' USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER activity_evidence_require_scan AFTER INSERT ON pmo.activity_evidence
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.file_content IS NOT NULL)
  EXECUTE FUNCTION pmo.require_clean_scan();

GRANT SELECT, INSERT ON pmo.evidence_scans TO pmo_app;
