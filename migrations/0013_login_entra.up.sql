-- Migração 0013: configuração do login pelo Entra ID (plano F5.1, seção 12).
-- O client secret NÃO fica aqui: vai para um arquivo do servidor. Aqui só a data em que foi trocado.
CREATE TABLE pmo.sso_settings (
  id                boolean PRIMARY KEY DEFAULT true CHECK (id),   -- garante linha única
  public_url        text NULL CHECK (char_length(public_url) BETWEEN 8 AND 300),
  tenant_id         uuid NULL,
  client_id         uuid NULL,
  secret_set_at     timestamptz NULL,
  secret_expires_on date NULL,            -- informado por quem cola o segredo, para o aviso de vencimento
  tested_at         timestamptz NULL,
  enabled           boolean NOT NULL DEFAULT false,
  updated_at        timestamptz NOT NULL DEFAULT now(),
  updated_by        bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  CONSTRAINT sso_enabled_needs_test CHECK (NOT enabled OR (
    public_url IS NOT NULL AND tenant_id IS NOT NULL AND client_id IS NOT NULL
    AND secret_set_at IS NOT NULL AND tested_at IS NOT NULL))
);

-- Mudar qualquer dado da conexão desliga o SSO até novo teste (S9), mesmo que o código erre.
CREATE FUNCTION pmo.sso_settings_reset_test() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.public_url, NEW.tenant_id, NEW.client_id, NEW.secret_set_at)
     IS DISTINCT FROM (OLD.public_url, OLD.tenant_id, OLD.client_id, OLD.secret_set_at) THEN
    NEW.tested_at := NULL;
    NEW.enabled   := false;
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER sso_settings_reset_test
  BEFORE UPDATE ON pmo.sso_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.sso_settings_reset_test();
CREATE TRIGGER sso_settings_no_delete
  BEFORE DELETE ON pmo.sso_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER sso_settings_no_truncate
  BEFORE TRUNCATE ON pmo.sso_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

INSERT INTO pmo.sso_settings DEFAULT VALUES;   -- nasce vazia e desligada

GRANT SELECT, UPDATE ON pmo.sso_settings TO pmo_app;   -- sem INSERT nem DELETE
