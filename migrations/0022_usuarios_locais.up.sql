-- Migração 0022: usuários locais com MFA, para empresa sem SSO (plano F9).
ALTER TABLE pmo.users
  ADD COLUMN local_login boolean NOT NULL DEFAULT false,      -- entra com senha do próprio sistema
  ADD COLUMN password_expires_at timestamptz NULL,            -- só na senha provisória
  DROP CONSTRAINT users_must_change_only_root,
  ADD CONSTRAINT users_local_not_root CHECK (NOT (local_login AND is_break_glass)),
  ADD CONSTRAINT users_must_change_only_password CHECK (NOT must_change_password OR is_break_glass OR local_login),
  ADD CONSTRAINT users_expiry_only_provisional CHECK (password_expires_at IS NULL OR (local_login AND must_change_password));

-- Segredo do aplicativo autenticador, cifrado (AES-256-GCM). A chave fica num arquivo do servidor, fora do banco e do backup.
CREATE TABLE pmo.user_mfa (
  user_id      bigint PRIMARY KEY REFERENCES pmo.users(id) ON DELETE RESTRICT,
  secret_enc   bytea NOT NULL CHECK (octet_length(secret_enc) = 48),  -- nonce 12 + segredo 20 + autenticação 16
  confirmed_at timestamptz NULL,                                      -- vazio = cadastro ainda não confirmado
  last_step    bigint NOT NULL DEFAULT 0 CHECK (last_step >= 0),      -- impede usar o mesmo código duas vezes
  created_at   timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT, INSERT, UPDATE, DELETE ON pmo.user_mfa TO pmo_app;

-- Senha conferida, código ainda não: a sessão só abre a tela do código e o sair.
ALTER TABLE pmo.sessions ADD COLUMN mfa_pending boolean NOT NULL DEFAULT false;
