# Plano G3: migração 0014, senha inicial do root e identificador da instalação

Status: **G3 aprovado pelo dono em 2026-12-22** ("De resto eu aprovo"). Ensaiada em 2026-12-22 num PostgreSQL 18 temporário com TLS. Os arquivos entram em `migrations/` junto com o código da 5.2.

## 1. Visão geral

Uma coluna em `pmo.users` (troca obrigatória de senha, só para o root) e uma tabela de linha única com o identificador da instalação. Plano F5.2.

## 2. SQL de ida (`0014_instalacao.up.sql`)

```sql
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
```

## 3. SQL de volta (`0014_instalacao.down.sql`)

```sql
-- Volta da 0014. Sem a coluna, a troca obrigatória deixa de existir: a senha inicial, que é
-- conhecida, é trocada antes por um valor que nenhuma senha confere. O root volta a entrar depois de "pmo-si break-glass reset".
UPDATE pmo.users SET password_hash = 'pbkdf2-sha256$invalida', updated_at = now() WHERE must_change_password;
DROP TABLE pmo.installation;
ALTER TABLE pmo.users DROP CONSTRAINT users_must_change_only_root, DROP COLUMN must_change_password;
```

## 4. Rollback e ensaio

- Rollback: `migrate down --to 13`, só em teste. Se a senha inicial ainda não tiver sido trocada, a volta a invalida, e o root só entra depois de `pmo-si break-glass reset`.
- Ensaiado: a volta devolve o schema idêntico; a troca obrigatória é recusada para quem não é root; apagar o identificador é recusado. O ensaio achou e corrigiu um defeito na volta: o banco não aceita root sem senha.

## 5. Suposição

- G3-S1. Bancos já instalados recebem um identificador na migração; o arquivo do servidor é criado no primeiro `install`.
