# Plano G3 — Migração 0001: identidade, RBAC, sessões e eventos de segurança

Data: 2026-12-20 · Gate: G3 · Funcionalidade: 1.1 · Estado: **aprovado pelo dono em 2026-12-20** (gate-log)
Zonas proibidas: migração de schema, autenticação/permissões e credenciais do banco.

Itens marcados **suposição** não vieram da spec, da ficha de risco nem de decisão do dono.

## 1. Visão geral

| Tabela | Para que serve | O que a aplicação (`pmo_app`) pode fazer |
| --- | --- | --- |
| `users` | Pessoas sintéticas e a conta `root` | SELECT, INSERT, UPDATE (sem DELETE) |
| `groups` | Grupos | SELECT, INSERT, UPDATE (sem DELETE) |
| `user_groups` | Pessoa ↔ grupo | SELECT, INSERT, DELETE |
| `roles` | Os 5 papéis (catálogo fixo) | só SELECT |
| `group_roles` | Grupo ↔ papel | SELECT, INSERT, DELETE |
| `permissions` | Catálogo de permissões | só SELECT |
| `role_permissions` | Papel ↔ permissão (a matriz do G1) | só SELECT |
| `sessions` | Sessões de login | SELECT, INSERT, UPDATE, DELETE |
| `security_events` | Log de segurança imutável | só SELECT e INSERT |

- Não existe tabela que ligue usuário direto a papel ou a permissão.
- O catálogo de papéis e permissões e a matriz papel → permissão ficam **na migração**. Assim, toda mudança de permissão vira uma migração nova e passa pelo G3. Grupos, usuários e grupo → papel ficam no **seed**, porque são dados sintéticos de teste. **Suposição.**
- A linha do `root` é criada pelo comando `pmo-si break-glass reset`, não pela migração.
- A tabela de controle `schema_migrations` é criada pelo executor de migrações (seção 5).

Travas no próprio banco (valem mesmo se o código da aplicação errar):

1. **O `root` não pode ser apagado** (D1): um trigger recusa DELETE da linha do root e qualquer mudança de `is_break_glass`, `subject` ou `active` nela. Também recusa promover outra pessoa a root. Um índice único impede existir um segundo root. `TRUNCATE` de `users` é recusado.
2. **Log imutável:** um trigger recusa UPDATE, DELETE e TRUNCATE em `security_events`, além de a aplicação nem ter essas permissões.
3. **Administrador nunca recebe `project.approve`** (spec §5): um trigger recusa essa linha em `role_permissions`. (O root aprova pelo código, não pela tabela: D1.1.)

## 2. SQL de ida (`migrations/0001_identidade_rbac.up.sql`)

O executor roda o arquivo inteiro numa única transação, como `pmo_migrator`.

```sql
-- Funções de proteção -----------------------------------------------------

CREATE FUNCTION pmo.refuse_change() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'operação % não permitida em %', TG_OP, TG_TABLE_NAME
    USING ERRCODE = 'insufficient_privilege';
END;
$$;

CREATE FUNCTION pmo.protect_break_glass() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'DELETE' THEN
    IF OLD.is_break_glass THEN
      RAISE EXCEPTION 'a conta break glass não pode ser apagada'
        USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN OLD;
  END IF;

  IF OLD.is_break_glass AND (
       NEW.is_break_glass IS DISTINCT FROM OLD.is_break_glass
    OR NEW.subject        IS DISTINCT FROM OLD.subject
    OR NEW.active         IS DISTINCT FROM OLD.active) THEN
    RAISE EXCEPTION 'a conta break glass não pode ser alterada desta forma'
      USING ERRCODE = 'insufficient_privilege';
  END IF;

  IF NOT OLD.is_break_glass AND NEW.is_break_glass THEN
    RAISE EXCEPTION 'não é permitido promover usuário a break glass'
      USING ERRCODE = 'insufficient_privilege';
  END IF;

  RETURN NEW;
END;
$$;

CREATE FUNCTION pmo.guard_admin_no_approve() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.permission_code = 'project.approve' AND EXISTS (
       SELECT 1 FROM pmo.roles WHERE id = NEW.role_id AND code = 'admin') THEN
    RAISE EXCEPTION 'o papel admin não pode receber project.approve'
      USING ERRCODE = 'check_violation';
  END IF;
  RETURN NEW;
END;
$$;

-- Usuários ----------------------------------------------------------------

CREATE TABLE pmo.users (
  id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  subject        text NOT NULL UNIQUE
                   CHECK (char_length(subject) BETWEEN 1 AND 255),
  display_name   text NOT NULL
                   CHECK (char_length(display_name) BETWEEN 1 AND 200),
  email          text NOT NULL
                   CHECK (char_length(email) BETWEEN 3 AND 254
                          AND position('@' IN email) > 1),
  password_hash  text NULL
                   CHECK (password_hash IS NULL
                          OR password_hash LIKE 'pbkdf2-sha256$%'),
  is_break_glass boolean NOT NULL DEFAULT false,
  active         boolean NOT NULL DEFAULT true,
  failed_logins  integer NOT NULL DEFAULT 0 CHECK (failed_logins >= 0),
  locked_until   timestamptz NULL,
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT users_break_glass_has_password
    CHECK (NOT is_break_glass OR password_hash IS NOT NULL)
);

CREATE UNIQUE INDEX users_email_lower_uq ON pmo.users (lower(email));
CREATE UNIQUE INDEX users_single_break_glass_uq
  ON pmo.users (is_break_glass) WHERE is_break_glass;

CREATE TRIGGER users_protect_break_glass
  BEFORE UPDATE OR DELETE ON pmo.users
  FOR EACH ROW EXECUTE FUNCTION pmo.protect_break_glass();
CREATE TRIGGER users_no_truncate
  BEFORE TRUNCATE ON pmo.users
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Grupos, papéis e permissões ---------------------------------------------

CREATE TABLE pmo.groups (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  description text NULL CHECK (description IS NULL OR char_length(description) <= 500),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX groups_name_lower_uq ON pmo.groups (lower(name));

CREATE TABLE pmo.user_groups (
  user_id    bigint NOT NULL REFERENCES pmo.users(id)  ON DELETE CASCADE,
  group_id   bigint NOT NULL REFERENCES pmo.groups(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, group_id)
);
CREATE INDEX user_groups_group_idx ON pmo.user_groups (group_id);

CREATE TABLE pmo.roles (
  id   smallint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  code text NOT NULL UNIQUE CHECK (code ~ '^[a-z][a-z_]{1,49}$')
);

CREATE TABLE pmo.group_roles (
  group_id   bigint   NOT NULL REFERENCES pmo.groups(id) ON DELETE CASCADE,
  role_id    smallint NOT NULL REFERENCES pmo.roles(id)  ON DELETE RESTRICT,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (group_id, role_id)
);
CREATE INDEX group_roles_role_idx ON pmo.group_roles (role_id);

CREATE TABLE pmo.permissions (
  code text PRIMARY KEY CHECK (code ~ '^[a-z]+(\.[a-z_]+)+$')
);

CREATE TABLE pmo.role_permissions (
  role_id         smallint NOT NULL REFERENCES pmo.roles(id)         ON DELETE RESTRICT,
  permission_code text     NOT NULL REFERENCES pmo.permissions(code) ON DELETE RESTRICT,
  PRIMARY KEY (role_id, permission_code)
);
CREATE TRIGGER role_permissions_admin_no_approve
  BEFORE INSERT OR UPDATE ON pmo.role_permissions
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_admin_no_approve();

-- Sessões -----------------------------------------------------------------

CREATE TABLE pmo.sessions (
  id_hash      bytea PRIMARY KEY CHECK (octet_length(id_hash) = 32),  -- SHA-256 do ID
  user_id      bigint NOT NULL REFERENCES pmo.users(id) ON DELETE CASCADE,
  csrf_token   bytea NOT NULL CHECK (octet_length(csrf_token) = 32),
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,                                  -- teto absoluto
  reauth_at    timestamptz NULL,
  CONSTRAINT sessions_expires_after_created CHECK (expires_at > created_at)
);
CREATE INDEX sessions_user_idx    ON pmo.sessions (user_id);
CREATE INDEX sessions_expires_idx ON pmo.sessions (expires_at);

-- Eventos de segurança (imutável) -----------------------------------------

CREATE TABLE pmo.security_events (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  occurred_at   timestamptz NOT NULL DEFAULT now(),
  actor_user_id bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  break_glass   boolean NOT NULL DEFAULT false,
  event_type    text NOT NULL CHECK (event_type ~ '^[a-z]+(\.[a-z_]+)+$'),
  result        text NOT NULL CHECK (result IN ('success', 'failure', 'denied')),
  detail        jsonb NOT NULL DEFAULT '{}'::jsonb
                  CHECK (jsonb_typeof(detail) = 'object'
                         AND octet_length(detail::text) <= 2000)
);
CREATE INDEX security_events_occurred_idx ON pmo.security_events (occurred_at);
CREATE INDEX security_events_actor_idx    ON pmo.security_events (actor_user_id, occurred_at);

CREATE TRIGGER security_events_immutable
  BEFORE UPDATE OR DELETE ON pmo.security_events
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER security_events_no_truncate
  BEFORE TRUNCATE ON pmo.security_events
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Catálogo (matriz aprovada no G1, seção 4.2) -----------------------------

INSERT INTO pmo.roles (code) VALUES
  ('member'), ('project_owner'), ('approver'), ('reader'), ('admin');

INSERT INTO pmo.permissions (code) VALUES
  ('project.view'), ('project.create'), ('project.manage'),
  ('activity.update_own'), ('project.approve'), ('team.dashboard.view'),
  ('admin.access'), ('admin.identity.manage'), ('admin.params.manage'),
  ('admin.retention.manage'), ('admin.siem.manage'), ('admin.audit.view');

INSERT INTO pmo.role_permissions (role_id, permission_code)
SELECT r.id, p.code
FROM (VALUES
  ('member',        'project.view'),
  ('member',        'project.create'),
  ('member',        'activity.update_own'),
  ('member',        'team.dashboard.view'),
  ('project_owner', 'project.view'),
  ('project_owner', 'project.create'),
  ('project_owner', 'project.manage'),
  ('project_owner', 'activity.update_own'),
  ('project_owner', 'team.dashboard.view'),
  ('approver',      'project.view'),
  ('approver',      'project.create'),
  ('approver',      'project.approve'),
  ('approver',      'team.dashboard.view'),
  ('reader',        'project.view'),
  ('reader',        'team.dashboard.view'),
  ('admin',         'project.view'),
  ('admin',         'team.dashboard.view'),
  ('admin',         'admin.access'),
  ('admin',         'admin.identity.manage'),
  ('admin',         'admin.params.manage'),
  ('admin',         'admin.retention.manage'),
  ('admin',         'admin.siem.manage'),
  ('admin',         'admin.audit.view')
) AS m(role_code, permission_code)
JOIN pmo.roles r       ON r.code = m.role_code
JOIN pmo.permissions p ON p.code = m.permission_code;
-- Esperado: 23 linhas. O teste de integração confere a contagem e a matriz.

-- Permissões da aplicação (mínimo necessário) -----------------------------

GRANT SELECT, INSERT, UPDATE         ON pmo.users, pmo.groups           TO pmo_app;
GRANT SELECT, INSERT, DELETE         ON pmo.user_groups, pmo.group_roles TO pmo_app;
GRANT SELECT                         ON pmo.roles, pmo.permissions, pmo.role_permissions TO pmo_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON pmo.sessions                    TO pmo_app;
GRANT SELECT, INSERT                 ON pmo.security_events             TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
```

## 3. SQL de volta (`migrations/0001_identidade_rbac.down.sql`)

```sql
DROP TABLE pmo.security_events;
DROP TABLE pmo.sessions;
DROP TABLE pmo.role_permissions;
DROP TABLE pmo.permissions;
DROP TABLE pmo.group_roles;
DROP TABLE pmo.roles;
DROP TABLE pmo.user_groups;
DROP TABLE pmo.groups;
DROP TABLE pmo.users;
DROP FUNCTION pmo.guard_admin_no_approve();
DROP FUNCTION pmo.protect_break_glass();
DROP FUNCTION pmo.refuse_change();
```

- Sem `IF EXISTS`: se o estado não for o esperado, a volta falha inteira em vez de seguir pela metade.
- **A volta apaga tudo desta migração, inclusive o `root` e o log de segurança.** Os triggers não disparam em `DROP TABLE`, e quem roda é o `pmo_migrator`, dono das tabelas. Isso é aceitável só no ambiente de teste, porque os dados são sintéticos e recriáveis.

## 4. Estratégia de rollback

1. **Falha durante a ida:** a migração inteira roda numa transação. Qualquer erro desfaz tudo e nada fica aplicado.
2. **Voltar depois de aplicada:** `pmo-si migrate down --to 0 --confirm-destroy`. O executor só aceita esse comando com `PMO_ENV=test` e com a confirmação explícita. Antes, ele sugere um `pg_dump` (opcional no teste). **Suposição.**
3. **Recuperar depois da volta:** `pmo-si migrate up`, `pmo-si seed` e `pmo-si break-glass reset`. Senhas novas são geradas e mostradas uma vez.
4. **Código:** voltar a migração junto com o commit da funcionalidade 1.1 (`git revert`), porque o código depende das tabelas.
5. **Integridade das migrações:** `schema_migrations` guarda versão, nome, SHA-256 do arquivo, data e quem aplicou. Se um arquivo já aplicado for alterado, o executor recusa rodar. Migração aplicada nunca é editada: a correção vira uma migração nova.
6. **Fora do teste (G5):** volta de migração que apaga log de segurança fica proibida; corrige-se para frente.

## 5. Executor de migrações (código, sem dependência nova)

- Arquivos `.sql` embutidos no binário (`embed`), em ordem numérica.
- Cria `pmo.schema_migrations (version int PRIMARY KEY, name text, checksum bytea, applied_at timestamptz, applied_by text)` se não existir.
- Bloqueio `pg_advisory_xact_lock` para dois processos não migrarem ao mesmo tempo.
- Só roda com a URL de migração (`PMO_MIGRATE_DATABASE_URL`, usuário `pmo_migrator`). O servidor web usa só `PMO_DATABASE_URL` (usuário `pmo_app`) e **não** aplica migração ao subir.

## 6. Preparação do PostgreSQL local (você roda, com `sudo`)

Eu não rodo `sudo` nem defino senha. Vou entregar estes passos em `docs/setup/postgres-local.md`:

**6.1 TLS.** Hoje o PostgreSQL 18 deste WSL está com `ssl = on`, mas usa o certificado "snakeoil" do Ubuntu, que não serve para `verify-full` em `localhost`. Os passos:
- Criar uma CA local e um certificado de servidor com SAN `localhost`, `127.0.0.1` e `::1`, validade de 1 ano, usando `openssl` (já instalado, 3.5.5).
- Chave do servidor em `/etc/postgresql/18/main/pmo-tls/`, dona `postgres`, permissão 600. O certificado da CA vai para `~/.config/pmo-si/root.crt`, fora do repositório. A chave da CA é apagada depois de assinar. **Suposição:** renovar = gerar de novo.
- `postgresql.conf`: `ssl_cert_file`, `ssl_key_file`, `ssl_min_protocol_version = 'TLSv1.3'`, `password_encryption = 'scram-sha-256'`.

**6.2 `pg_hba.conf`** (só para os bancos do projeto):
```
local     pmo_si,pmo_si_test  pmo_app,pmo_migrator                reject
hostssl   pmo_si,pmo_si_test  pmo_app,pmo_migrator  127.0.0.1/32  scram-sha-256
hostssl   pmo_si,pmo_si_test  pmo_app,pmo_migrator  ::1/128       scram-sha-256
hostnossl pmo_si,pmo_si_test  all                   0.0.0.0/0     reject
hostnossl pmo_si,pmo_si_test  all                   ::/0          reject
```
Resultado: os usuários do projeto só conectam por TLS, com senha SCRAM, a partir da própria máquina.

**6.3 Usuários e bancos** (como `postgres`):
```sql
CREATE ROLE pmo_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
CREATE ROLE pmo_app      LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE CONNECTION LIMIT 20;
\password pmo_migrator
\password pmo_app

CREATE DATABASE pmo_si      OWNER pmo_migrator;
CREATE DATABASE pmo_si_test OWNER pmo_migrator;
-- Em cada banco (\c pmo_si e depois \c pmo_si_test):
REVOKE ALL ON DATABASE <banco> FROM PUBLIC;
GRANT CONNECT ON DATABASE <banco> TO pmo_app;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA pmo AUTHORIZATION pmo_migrator;
GRANT USAGE ON SCHEMA pmo TO pmo_app;
```
E depois: `ALTER ROLE pmo_app SET search_path = pmo;` e o mesmo para `pmo_migrator`.

- O `pmo_app` não cria, altera nem apaga tabelas (sem DDL). Só o `pmo_migrator` faz isso (baseline §7).
- As senhas só existem no seu `.env`, que você mesmo cria. Eu não leio esse arquivo (ele está negado em `.claude/settings.json`). As variáveis ficam descritas, sem valores, em `docs/config.md`.

**6.4 Strings de conexão** (formato, sem senha):
```
PMO_DATABASE_URL=postgres://pmo_app:<senha>@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=/home/matheus/.config/pmo-si/root.crt
PMO_MIGRATE_DATABASE_URL=postgres://pmo_migrator:<senha>@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=...
PMO_TEST_DATABASE_URL / PMO_TEST_MIGRATE_DATABASE_URL: o mesmo, apontando para pmo_si_test
```

## 7. Mudanças no código ligadas a esta migração

`internal/db/migrate.go` (executor), `migrations/*.sql` embutidos, `internal/auth` e `internal/rbac` lendo essas tabelas, comandos `migrate`, `seed` e `break-glass reset` em `cmd/pmo-si`. Tudo já listado no plano G1, seção 5.

## 8. Testes da migração (integração, no banco `pmo_si_test`)

- A migração sobe, desce e sobe de novo sem erro, e o catálogo fica igual.
- Há 23 linhas em `role_permissions`, e a matriz bate com a seção 4.2 do G1.
- Inserir `admin` + `project.approve` → erro.
- Apagar o root, mudar `is_break_glass`, `subject` ou `active` dele, ou criar um segundo root → erro.
- UPDATE, DELETE ou TRUNCATE em `security_events` → erro, tanto como `pmo_app` (sem permissão) quanto como `pmo_migrator` (trigger).
- O `pmo_app` não consegue `CREATE TABLE`, `DROP`, `ALTER`, nem DELETE em `users` ou `groups`.
- Não existe coluna `user_id` em nenhuma tabela de papel ou permissão (conferido pelo catálogo do banco).
- Um arquivo de migração alterado depois de aplicado → o executor recusa.

### Verificação prévia (2026-12-20)

O SQL das seções 2 e 3 foi rodado num PostgreSQL 18 temporário, criado na pasta de rascunho da sessão e apagado depois. O banco local do dono não foi tocado. Resultado:
- A ida aplicou e criou 23 linhas em `role_permissions`. Volta e nova ida funcionaram, com as mesmas 23 linhas.
- Cada operação abaixo falhou com erro, como esperado: admin + `project.approve`; apagar o root; desativar o root; segundo root; promover a root; `TRUNCATE users`; UPDATE no log pelo `pmo_app`; DELETE e TRUNCATE no log pelo `pmo_migrator`; `CREATE TABLE` e DELETE em `users` pelo `pmo_app`.
- O `pmo_app` consegue gravar evento e atualizar as tentativas falhas do root, que é o necessário para o bloqueio funcionar.

## 9. Suposições do G3

- G3-S1. Catálogo de papéis e permissões e a matriz na migração; grupos, usuários e grupo → papel no seed.
- G3-S2. Schema próprio `pmo`, criado na preparação (fora da migração).
- G3-S3. Sem DELETE em `users` e `groups` para a aplicação por enquanto. Desativar (`active = false`) substitui apagar, e a 1.1b decide isso.
- G3-S4. `security_events.actor_user_id` com `ON DELETE RESTRICT`: quem tem evento no log não some do banco.
- G3-S5. E-mail do root no formato `root@pmo-si.invalid` (`.invalid` é um domínio reservado que nunca existe de verdade).
- G3-S6. Limite de 2.000 bytes no detalhe do evento, para ninguém despejar dados grandes no log.
- G3-S7. TLS 1.3 como mínimo; certificado local de 1 ano; chave da CA apagada após assinar.
- G3-S8. Banco separado `pmo_si_test` para os testes de integração.
- G3-S9. Volta de migração só com `PMO_ENV=test` e confirmação explícita.
- G3-S10. Bloqueio por tentativas também vale para o root (S8 do G1). Risco: alguém pode bloquear o root por 15 min errando a senha de propósito. No teste é aceitável, e o evento fica registrado. Reavaliar no G5.
