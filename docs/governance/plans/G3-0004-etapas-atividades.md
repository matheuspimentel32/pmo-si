# Plano G3: migração 0004, etapas e atividades

Status: **G3 aprovado pelo dono em 2026-12-21** ("Aprovo"). Ligada ao plano F1.4 (G1 aprovado em 2026-12-21). O SQL entra em `migrations/` junto com o código da 1.4, depois do G4 da 1.3.

## 1. Visão geral
- `pmo.stages`: etapas do projeto, com nome e ordem.
- `pmo.activities`: atividades, com responsável, prazo, status e peso.
- `pmo.guard_plan_update()`: item removido não muda mais; projeto e data de criação nunca mudam.
- O histórico usa a tabela `pmo.project_history`, que já existe e é imutável.
- Nenhuma tabela existente é alterada.

## 2. SQL de ida (`migrations/0004_etapas_atividades.up.sql`)

```sql
-- Migração 0004: etapas e atividades (plano G3-0004, funcionalidade 1.4).

-- Remover é marcar (D3 = A). Linha removida não muda mais; projeto e criação nunca mudam.
CREATE FUNCTION pmo.guard_plan_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.removed_at IS NOT NULL
     OR NEW.project_id IS DISTINCT FROM OLD.project_id
     OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
    RAISE EXCEPTION 'item removido, projeto e data de criação não mudam em %', TG_TABLE_NAME
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

-- Etapas ------------------------------------------------------------------

CREATE TABLE pmo.stages (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
  position   integer NOT NULL CHECK (position > 0),
  version    integer NOT NULL DEFAULT 1 CHECK (version > 0),
  removed_at timestamptz NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  -- Alvo da chave composta das atividades.
  CONSTRAINT stages_id_project_key UNIQUE (id, project_id)
);
CREATE INDEX stages_project_idx ON pmo.stages (project_id, position) WHERE removed_at IS NULL;

-- Atividades --------------------------------------------------------------

CREATE TABLE pmo.activities (
  id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id       bigint NOT NULL,
  stage_id         bigint NOT NULL,
  title            text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
  assignee_user_id bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  due_date         date NOT NULL,
  status           text NOT NULL DEFAULT 'todo'
                     CHECK (status IN ('todo', 'in_progress', 'blocked', 'done')),
  weight           integer NOT NULL DEFAULT 1 CHECK (weight BETWEEN 1 AND 100),
  version          integer NOT NULL DEFAULT 1 CHECK (version > 0),
  removed_at       timestamptz NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  -- A etapa é sempre do mesmo projeto da atividade.
  CONSTRAINT activities_stage_same_project
    FOREIGN KEY (stage_id, project_id) REFERENCES pmo.stages (id, project_id) ON DELETE RESTRICT
);
CREATE INDEX activities_project_idx  ON pmo.activities (project_id, stage_id, due_date) WHERE removed_at IS NULL;
CREATE INDEX activities_assignee_idx ON pmo.activities (assignee_user_id, due_date) WHERE removed_at IS NULL;

-- Gatilhos ----------------------------------------------------------------

CREATE TRIGGER stages_guard_update
  BEFORE UPDATE ON pmo.stages
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_plan_update();
CREATE TRIGGER stages_no_delete
  BEFORE DELETE ON pmo.stages
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER stages_no_truncate
  BEFORE TRUNCATE ON pmo.stages
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER activities_guard_update
  BEFORE UPDATE ON pmo.activities
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_plan_update();
CREATE TRIGGER activities_no_delete
  BEFORE DELETE ON pmo.activities
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER activities_no_truncate
  BEFORE TRUNCATE ON pmo.activities
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Permissões da aplicação (mínimo necessário): sem DELETE nem TRUNCATE ------

GRANT SELECT, INSERT, UPDATE ON pmo.stages, pmo.activities TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
```

## 3. SQL de volta (`migrations/0004_etapas_atividades.down.sql`)

```sql
-- Volta da 0004. Apaga etapas e atividades (só PMO_ENV=test).
-- O histórico do projeto fica; os gatilhos saem com as tabelas.
DROP TABLE pmo.activities;
DROP TABLE pmo.stages;
DROP FUNCTION pmo.guard_plan_update();
```

## 4. Estratégia de rollback
1. **Falha durante a ida:** a migração roda numa transação; qualquer erro desfaz tudo.
2. **Voltar depois de aplicada:** `pmo-si migrate down --to 3 --confirm-destroy` (só com `PMO_ENV=test`). **Perde todas as etapas e atividades.** Projetos, histórico e eventos ficam.
3. **Código:** voltar junto com o código da 1.4. Sem as tabelas, a ficha do projeto da 1.4 dá erro interno.
4. **Recuperar:** `migrate up` recria as tabelas vazias.
5. Migração aplicada nunca é editada; correção vira migração nova.

## 5. Teste do SQL desta proposta (2026-12-21)
Feito pelo assistente num PostgreSQL 18.7 temporário e isolado, já apagado, sem usar o `.env` nem os bancos do dono:
- Ida, volta e ida de novo, depois das migrações 0001 a 0003: ok.
- Recusados: atividade em etapa de outro projeto, trocar de projeto, DELETE por `pmo_app` e por `pmo_migrator`, TRUNCATE por `pmo_migrator`, status e peso inválidos, alterar ou restaurar item removido.
- Aceitos para `pmo_app`: inserir, mudar status, reordenar e marcar como removido.

Os mesmos casos viram testes em `internal/itest` na implementação.

## 6. Suposições do G3
- G3-S1. Restaurar item removido não é possível; cria-se outro.
- G3-S2. `version` sobe a cada mudança e serve para recusar gravação de tela desatualizada.
- G3-S3. "Etapa só sai vazia", o motivo da remoção, os limites (S9) e quem pode receber atividade (S2) são conferidos só no servidor, com o projeto travado e com teste.
- G3-S4. O banco aceita qualquer troca entre os quatro status; reabrir é permitido (S5 do plano).
- G3-S5. A ordem das etapas não tem unicidade no banco; empate é resolvido pelo id.
- G3-S6. No histórico, `detail` guarda ids, valores antigos e novos. Pessoas só por id. Os eventos de segurança nunca levam título nem motivo.
