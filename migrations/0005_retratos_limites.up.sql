-- Migração 0005: retrato diário e limites da saúde (plano F2.1).

-- Foto do dia pode ser refeita no mesmo dia; a de dias anteriores nunca muda.
CREATE FUNCTION pmo.guard_snapshot_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.snapshot_date <> (now() AT TIME ZONE 'America/Sao_Paulo')::date
     OR NEW.snapshot_date IS DISTINCT FROM OLD.snapshot_date
     OR NEW.project_id IS DISTINCT FROM OLD.project_id THEN
    RAISE EXCEPTION 'retrato de outro dia não muda'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

CREATE TABLE pmo.project_snapshots (
  project_id     bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  snapshot_date  date NOT NULL,
  total_weight   integer NOT NULL CHECK (total_weight >= 0),
  planned_weight integer NOT NULL CHECK (planned_weight BETWEEN 0 AND total_weight),
  done_weight    integer NOT NULL CHECK (done_weight BETWEEN 0 AND total_weight),
  taken_at       timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, snapshot_date)
);

CREATE TRIGGER project_snapshots_guard_update
  BEFORE UPDATE ON pmo.project_snapshots
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_snapshot_update();
CREATE TRIGGER project_snapshots_no_delete
  BEFORE DELETE ON pmo.project_snapshots
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_snapshots_no_truncate
  BEFORE TRUNCATE ON pmo.project_snapshots
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Limites da saúde: linha única, com os valores usados hoje no código.
CREATE TABLE pmo.health_settings (
  id           boolean PRIMARY KEY DEFAULT true CHECK (id),
  stalled_days integer NOT NULL DEFAULT 7  CHECK (stalled_days BETWEEN 1 AND 90),
  tolerance    integer NOT NULL DEFAULT 10 CHECK (tolerance BETWEEN 0 AND 100),
  soon_days    integer NOT NULL DEFAULT 2  CHECK (soon_days BETWEEN 0 AND 30),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  updated_by   bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE TRIGGER health_settings_no_delete
  BEFORE DELETE ON pmo.health_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER health_settings_no_truncate
  BEFORE TRUNCATE ON pmo.health_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
INSERT INTO pmo.health_settings DEFAULT VALUES;

GRANT SELECT, INSERT, UPDATE ON pmo.project_snapshots TO pmo_app;  -- sem DELETE
GRANT SELECT, UPDATE         ON pmo.health_settings   TO pmo_app;  -- sem INSERT nem DELETE
