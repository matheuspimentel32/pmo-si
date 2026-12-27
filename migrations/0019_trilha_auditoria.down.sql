-- Volta da 0019. Perde a origem e a requisição dos eventos (IP, navegador, método e rota).
ALTER TABLE pmo.siem_settings DROP CONSTRAINT siem_settings_categories_check;
UPDATE pmo.siem_settings SET categories = array_remove(categories, 'system');
ALTER TABLE pmo.siem_settings ALTER COLUMN categories
  SET DEFAULT ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin'];
ALTER TABLE pmo.siem_settings ADD CONSTRAINT siem_settings_categories_check
  CHECK (categories <@ ARRAY['auth', 'breakglass', 'access', 'identity', 'project', 'params', 'report', 'admin']);
ALTER TABLE pmo.security_events
  DROP COLUMN severity, DROP COLUMN user_agent, DROP COLUMN path, DROP COLUMN http_method,
  DROP COLUMN source_ip, DROP COLUMN request_id;
