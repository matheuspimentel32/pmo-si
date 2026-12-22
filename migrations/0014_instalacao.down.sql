-- Volta da 0014. Sem a coluna, a troca obrigatória deixa de existir: a senha inicial, que é
-- conhecida, é trocada antes por um valor que nenhuma senha confere. O root volta a entrar depois de "pmo-si break-glass reset".
UPDATE pmo.users SET password_hash = 'pbkdf2-sha256$invalida', updated_at = now() WHERE must_change_password;
DROP TABLE pmo.installation;
ALTER TABLE pmo.users DROP CONSTRAINT users_must_change_only_root, DROP COLUMN must_change_password;
