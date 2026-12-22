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
