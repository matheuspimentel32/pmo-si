-- Volta da 0022. Os usuários locais continuam cadastrados, mas perdem a senha e o MFA e não entram mais.
-- As sessões deles são encerradas: sem a coluna, uma sessão à espera do código viraria sessão completa.
DELETE FROM pmo.sessions s USING pmo.users u WHERE u.id = s.user_id AND (u.local_login OR s.mfa_pending);
ALTER TABLE pmo.sessions DROP COLUMN mfa_pending;
DROP TABLE pmo.user_mfa;
UPDATE pmo.users SET password_hash = NULL, must_change_password = false, password_expires_at = NULL WHERE local_login;
ALTER TABLE pmo.users
  DROP CONSTRAINT users_expiry_only_provisional,
  DROP CONSTRAINT users_must_change_only_password,
  DROP CONSTRAINT users_local_not_root,
  DROP COLUMN password_expires_at,
  DROP COLUMN local_login,
  ADD CONSTRAINT users_must_change_only_root CHECK (NOT must_change_password OR is_break_glass);
