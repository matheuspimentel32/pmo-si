-- Migração 0002: configuração de identidade (plano G3-0002, regra P5 da 1.1b).

CREATE TABLE pmo.identity_settings (
  id                boolean PRIMARY KEY DEFAULT true CHECK (id),   -- garante linha única
  allow_self_assign boolean NOT NULL,
  updated_at        timestamptz NOT NULL DEFAULT now(),
  updated_by        bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);

CREATE TRIGGER identity_settings_no_delete
  BEFORE DELETE ON pmo.identity_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER identity_settings_no_truncate
  BEFORE TRUNCATE ON pmo.identity_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

INSERT INTO pmo.identity_settings (allow_self_assign) VALUES (false);  -- D6 = A: desligada

GRANT SELECT, UPDATE ON pmo.identity_settings TO pmo_app;   -- sem INSERT nem DELETE
