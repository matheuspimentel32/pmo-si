# Plano G3: migração 0002, configuração de identidade (autoatribuição)

Status: **G3 aprovado pelo dono em 2026-12-20** ("Aprovo"). Ligada ao adendo de 2026-12-20 do plano F1.1b (regra P5).

## 1. Visão geral
Uma tabela nova, de linha única e tipada, para a configuração "pessoa pode alterar o próprio acesso". Sem tabela genérica de chave e valor: o banco valida o tipo e não há como criar chaves soltas. As configurações futuras (retenção, SIEM, parâmetros) ganham tabelas próprias nas funcionalidades delas. **Suposição.**

## 2. SQL de ida (`migrations/0002_config_identidade.up.sql`)

```sql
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
```

## 3. SQL de volta (`migrations/0002_config_identidade.down.sql`)

```sql
DROP TABLE pmo.identity_settings;   -- os gatilhos saem junto; a função refuse_change é da 0001 e fica
```

## 4. Estratégia de rollback
1. **Falha durante a ida:** a migração roda numa transação; qualquer erro desfaz tudo.
2. **Voltar depois de aplicada:** `pmo-si migrate down --to 1 --confirm-destroy` (só com `PMO_ENV=test`). Perde apenas o valor da configuração; os eventos `identity.settings.update` continuam no log de segurança.
3. **Código:** voltar a migração junto com o commit da 1.1b (`git revert`). Sem a tabela, o servidor trata a configuração como desligada (S12) e a tela de configuração mostra erro interno; as demais telas seguem funcionando.
4. **Recuperar:** `pmo-si migrate up` recria a linha com o valor inicial da D6.
5. Migração aplicada nunca é editada; correção vira migração nova (regra da 0001).

## 5. Mudanças no código ligadas a esta migração
- `internal/identity`: leitura e gravação da configuração (com evento na mesma transação) e regra P5 dentro do `inTx`, sob o mesmo bloqueio consultivo.
- `internal/web`: tela `GET|POST /admin/identidade/config` e textos nos dois dicionários.

## 6. Testes da migração (integração, `pmo_si_test`)
- Ida, volta e ida de novo, com o executor atual.
- Linha única: um segundo INSERT falha (como `pmo_migrator`); `pmo_app` não consegue INSERT nem DELETE.
- DELETE e TRUNCATE recusados também para `pmo_migrator`.
- Valor inicial igual à D6.

## 7. Suposições do G3
- G3-S1. Tabela tipada de linha única, não chave e valor.
- G3-S2. `updated_by` guarda só o id (sem nome nem e-mail); o histórico completo fica no log de segurança.
- G3-S3. Sem preparação nova no PostgreSQL local (mesmos usuários `pmo_app` e `pmo_migrator`).
