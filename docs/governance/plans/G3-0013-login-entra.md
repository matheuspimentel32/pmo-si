# Plano G3: migração 0013, configuração do login pelo Entra ID

Status: **G3 aprovado pelo dono em 2026-12-22** ("De resto eu aprovo"). Ensaiada em 2026-12-22 num PostgreSQL 18 temporário com TLS. Arquivos em `migrations/`.

## 1. Visão geral

Tabela nova, de linha única, como a 0002. Guarda endereço público, Tenant ID, Client ID, datas e situação. **O client secret não entra no banco nem no backup:** fica num arquivo do servidor, com permissão só para o processo. Plano F5.1, seção 12.

## 2. SQL de ida (`0013_login_entra.up.sql`)

```sql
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
```

## 3. SQL de volta (`0013_login_entra.down.sql`)

```sql
-- Volta da 0013. A função refuse_change é da 0001 e fica.
DROP TABLE pmo.sso_settings;
DROP FUNCTION pmo.sso_settings_reset_test();
```

## 4. Rollback e ensaio

- Rollback: `migrate down --to 12`, só em teste. Perde só a configuração do SSO, que é preenchida de novo na tela. Nada existente é alterado.
- Ensaiado: a volta devolve o schema idêntico; ligar sem teste, inserir e apagar são recusados; trocar o Client ID desliga o SSO e apaga o teste, mesmo pedindo para ficar ligado.

## 5. Suposição

- G3-S1. Quem cola o segredo informa o vencimento, porque o Entra ID não o informa ao sistema.
