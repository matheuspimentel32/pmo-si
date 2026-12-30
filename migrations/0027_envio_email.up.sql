-- Migração 0027: envio real de e-mail pelo Microsoft Graph (plano F15).
-- O client secret NÃO fica aqui: vai para um arquivo do servidor, como na 0013.
CREATE TABLE pmo.mail_settings (
  id                boolean PRIMARY KEY DEFAULT true CHECK (id),   -- garante linha única
  public_url        text NULL CHECK (char_length(public_url) BETWEEN 8 AND 300),   -- para os links do e-mail
  tenant_id         uuid NULL,
  client_id         uuid NULL,
  sender            text NULL CHECK (char_length(sender) BETWEEN 3 AND 254),
  secret_set_at     timestamptz NULL,
  secret_expires_on date NULL,
  tested_at         timestamptz NULL,
  enabled           boolean NOT NULL DEFAULT false,
  after_id          bigint NOT NULL DEFAULT 0,   -- só saem alertas depois deste, gravado ao ligar
  updated_at        timestamptz NOT NULL DEFAULT now(),
  updated_by        bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  CONSTRAINT mail_enabled_needs_test CHECK (NOT enabled OR (
    public_url IS NOT NULL AND tenant_id IS NOT NULL AND client_id IS NOT NULL AND sender IS NOT NULL
    AND secret_set_at IS NOT NULL AND tested_at IS NOT NULL))
);

-- Mudar a conexão ou o remetente desliga o envio até novo teste, mesmo que o código erre.
CREATE FUNCTION pmo.mail_settings_reset_test() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.tenant_id, NEW.client_id, NEW.sender, NEW.secret_set_at)
     IS DISTINCT FROM (OLD.tenant_id, OLD.client_id, OLD.sender, OLD.secret_set_at) THEN
    NEW.tested_at := NULL;
    NEW.enabled   := false;
  END IF;
  RETURN NEW;
END;
$$;
CREATE TRIGGER mail_settings_reset_test
  BEFORE UPDATE ON pmo.mail_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.mail_settings_reset_test();
CREATE TRIGGER mail_settings_no_delete
  BEFORE DELETE ON pmo.mail_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER mail_settings_no_truncate
  BEFORE TRUNCATE ON pmo.mail_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

INSERT INTO pmo.mail_settings DEFAULT VALUES;   -- nasce vazia e desligada

-- Situação de cada envio. A caixa de saída continua sem alteração; aqui não há endereço nem texto.
CREATE TABLE pmo.mail_deliveries (
  outbox_id       bigint PRIMARY KEY REFERENCES pmo.outbox(id) ON DELETE RESTRICT,
  status          text NOT NULL CHECK (status IN ('sending', 'retry', 'sent', 'failed', 'skipped')),
  attempts        integer NOT NULL DEFAULT 1 CHECK (attempts >= 1),
  next_attempt_at timestamptz NOT NULL,   -- em 'sending', quando o envio é dado como interrompido
  reason          text NULL CHECK (reason ~ '^[a-z_]{1,40}$'),
  updated_at      timestamptz NOT NULL DEFAULT now()
);

-- Resultado final não muda: um e-mail enviado nunca volta para a fila.
CREATE TRIGGER mail_deliveries_final
  BEFORE UPDATE ON pmo.mail_deliveries
  FOR EACH ROW WHEN (OLD.status IN ('sent', 'failed', 'skipped')) EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER mail_deliveries_no_delete
  BEFORE DELETE ON pmo.mail_deliveries
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER mail_deliveries_no_truncate
  BEFORE TRUNCATE ON pmo.mail_deliveries
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, UPDATE         ON pmo.mail_settings   TO pmo_app;   -- sem INSERT nem DELETE
GRANT SELECT, INSERT, UPDATE ON pmo.mail_deliveries TO pmo_app;
