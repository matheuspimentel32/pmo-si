-- Migração 0019: origem e gravidade na trilha de auditoria (plano F8, item 8.2; OWASP Logging Cheat Sheet).
-- Eventos antigos ficam com a origem vazia (NULL). O gatilho que recusa alteração continua valendo.
ALTER TABLE pmo.security_events
  ADD COLUMN request_id  text NULL CHECK (request_id ~ '^[0-9a-f]{32}$'),
  ADD COLUMN source_ip   inet NULL,
  ADD COLUMN http_method text NULL CHECK (http_method ~ '^[A-Z]{1,10}$'),
  ADD COLUMN path        text NULL CHECK (char_length(path) BETWEEN 1 AND 200),   -- sem a parte depois do "?"
  ADD COLUMN user_agent  text NULL CHECK (char_length(user_agent) BETWEEN 1 AND 200),
  -- Calculada pelo banco: vale também para os eventos antigos e ninguém consegue informar outra.
  ADD COLUMN severity    text NOT NULL GENERATED ALWAYS AS (
    CASE
      WHEN result = 'denied' AND split_part(event_type, '.', 1) <> 'auth' THEN 'critical'
      WHEN result <> 'success'
        OR event_type IN ('breakglass.login', 'breakglass.reset', 'breakglass.password_change', 'access.audit_export')
        OR split_part(event_type, '.', 1) IN ('identity', 'params', 'admin', 'system') THEN 'warning'
      ELSE 'info'
    END) STORED;
CREATE INDEX security_events_request_idx ON pmo.security_events (request_id) WHERE request_id IS NOT NULL;

-- Categoria nova: início e parada do sistema e erros internos.
ALTER TABLE pmo.siem_settings DROP CONSTRAINT siem_settings_categories_check;
ALTER TABLE pmo.siem_settings ADD CONSTRAINT siem_settings_categories_check
  CHECK (categories <@ ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin', 'system']);
ALTER TABLE pmo.siem_settings ALTER COLUMN categories
  SET DEFAULT ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin', 'system'];
