-- Migração 0007: alertas em modo simulação e preferências (plano F2.3).

-- Preferência de cada pessoa. Sem linha, valem os padrões do código (tudo ligado, pt-BR).
CREATE TABLE pmo.notification_preferences (
  user_id    bigint PRIMARY KEY REFERENCES pmo.users(id) ON DELETE CASCADE,
  immediate  boolean NOT NULL,
  daily      boolean NOT NULL,
  weekly     boolean NOT NULL,
  lang       text NOT NULL CHECK (lang IN ('pt-BR', 'en-US')),
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Canal da equipe no Teams: linha única.
CREATE TABLE pmo.teams_settings (
  id         boolean PRIMARY KEY DEFAULT true CHECK (id),
  enabled    boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL DEFAULT now(),
  updated_by bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT
);
CREATE TRIGGER teams_settings_no_delete
  BEFORE DELETE ON pmo.teams_settings
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER teams_settings_no_truncate
  BEFORE TRUNCATE ON pmo.teams_settings
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
INSERT INTO pmo.teams_settings DEFAULT VALUES;

-- Caixa de saída. Guarda só ids e contagens: os títulos são lidos na hora de mostrar, para não
-- criar cópia de texto livre fora do alcance da anonimização. Nada é enviado: o status é fixo.
CREATE TABLE pmo.outbox (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  channel    text NOT NULL CHECK (channel IN ('email', 'teams')),
  user_id    bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  kind       text NOT NULL CHECK (kind IN ('approval', 'unblocked', 'daily', 'weekly', 'team')),
  lang       text NOT NULL CHECK (lang IN ('pt-BR', 'en-US')),
  items      jsonb NOT NULL CHECK (jsonb_typeof(items) = 'array'),
  dedupe_key text NOT NULL UNIQUE CHECK (char_length(dedupe_key) BETWEEN 1 AND 200),
  status     text NOT NULL DEFAULT 'simulated' CHECK (status = 'simulated'),
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT outbox_recipient CHECK ((channel = 'email') = (user_id IS NOT NULL))
);
CREATE INDEX outbox_user_idx ON pmo.outbox (user_id, kind, created_at);

CREATE TRIGGER outbox_immutable
  BEFORE UPDATE OR DELETE ON pmo.outbox
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER outbox_no_truncate
  BEFORE TRUNCATE ON pmo.outbox
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

GRANT SELECT, INSERT, UPDATE ON pmo.notification_preferences TO pmo_app;
GRANT SELECT, UPDATE         ON pmo.teams_settings           TO pmo_app;
GRANT SELECT, INSERT         ON pmo.outbox                   TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
