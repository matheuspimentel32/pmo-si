-- Migração 0014: senha inicial do root e identificador da instalação (plano F5.2).
ALTER TABLE pmo.users
  ADD COLUMN must_change_password boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT users_must_change_only_root CHECK (NOT must_change_password OR is_break_glass);

-- Comparado com um arquivo do servidor: diferente = banco restaurado em outro servidor.
CREATE TABLE pmo.installation (
  id           boolean PRIMARY KEY DEFAULT true CHECK (id),   -- garante linha única
  instance_id  uuid NOT NULL,
  installed_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER installation_no_delete
  BEFORE DELETE ON pmo.installation
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER installation_no_truncate
  BEFORE TRUNCATE ON pmo.installation
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

INSERT INTO pmo.installation (instance_id) VALUES (gen_random_uuid());

GRANT SELECT, UPDATE ON pmo.installation TO pmo_app;   -- sem INSERT nem DELETE
