-- Migração 0020: acesso por projeto (plano F8, item 8.3). Projeto que já existe continua aberto (S1).
ALTER TABLE pmo.projects ADD COLUMN restricted boolean NOT NULL DEFAULT false;

-- Pessoas ou grupos que acompanham o projeto, com nível. Não dá papel nem permissão: quem não tem
-- project.view pela cadeia grupo -> papel continua sem abrir nada. Quem, quando e o antes ficam no
-- histórico e na trilha, que são imutáveis; por isso a linha daqui pode ser apagada.
CREATE TABLE pmo.project_access (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  user_id    bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  group_id   bigint NULL REFERENCES pmo.groups(id) ON DELETE RESTRICT,
  level      text NOT NULL CHECK (level IN ('view', 'comment')),
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT project_access_target CHECK (num_nonnulls(user_id, group_id) = 1),
  CONSTRAINT project_access_user_uq UNIQUE (project_id, user_id),
  CONSTRAINT project_access_group_uq UNIQUE (project_id, group_id)
);
CREATE INDEX project_access_user_idx  ON pmo.project_access (user_id)  WHERE user_id IS NOT NULL;
CREATE INDEX project_access_group_idx ON pmo.project_access (group_id) WHERE group_id IS NOT NULL;

GRANT SELECT, INSERT, DELETE ON pmo.project_access TO pmo_app;
GRANT UPDATE (level) ON pmo.project_access TO pmo_app;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
