-- Volta da 0011 (só PMO_ENV=test). O que já foi anonimizado não volta.
-- Os prazos são desligados: na regra da 0010, um prazo ativo apagaria também títulos e etapas.
UPDATE pmo.retention_settings SET user_days = NULL, project_days = NULL;

-- Função como na 0010.
CREATE OR REPLACE FUNCTION pmo.anonymize_due() RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pmo, pg_temp AS $$
DECLARE
  cfg   pmo.retention_settings%ROWTYPE;
  item  bigint;
  total integer := 0;
BEGIN
  SELECT * INTO cfg FROM pmo.retention_settings WHERE id FOR UPDATE;
  PERFORM set_config('pmo.anonymizing', 'on', true);

  -- Projeto arquivado há mais de N dias: textos livres saem; datas, status, pesos e ids ficam.
  FOR item IN SELECT p.id FROM pmo.projects p
      WHERE cfg.project_days IS NOT NULL AND p.archived AND p.anonymized_at IS NULL
        AND p.updated_at <= now() - make_interval(days => cfg.project_days)
      ORDER BY p.id LIMIT 100 FOR UPDATE LOOP
    UPDATE pmo.projects SET title = 'Projeto anonimizado ' || item, objective = 'Anonimizado', jira_key = NULL,
      anonymized_at = now() WHERE id = item;
    UPDATE pmo.stages SET name = 'Etapa ' || position WHERE project_id = item;
    UPDATE pmo.dependencies d SET external_party = CASE WHEN d.kind = 'external' THEN 'Anonimizado' END, note = NULL
      FROM pmo.activities a WHERE a.id = d.activity_id AND a.project_id = item;
    UPDATE pmo.activities SET title = 'Atividade ' || id, jira_key = NULL WHERE project_id = item;
    UPDATE pmo.project_history SET reason = CASE WHEN reason IS NOT NULL THEN 'Anonimizado' END,
      detail = detail - ARRAY['item', 'from_title', 'to_title', 'from_stage', 'to_stage', 'to_dependency', 'from_jira', 'to_jira']
      WHERE project_id = item;
    -- Outros projetos que esperavam por este guardam o título dele no próprio histórico.
    UPDATE pmo.project_history h SET detail = h.detail - 'to_dependency'
      FROM pmo.dependencies d LEFT JOIN pmo.activities ba ON ba.id = d.blocking_activity_id
      WHERE h.detail->>'dependency_id' = d.id::text AND item IN (d.blocking_project_id, ba.project_id);
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'project', 'item_id', item::text, 'rule_days', cfg.project_days::text));
    total := total + 1;
  END LOOP;

  -- Pessoa desativada há mais de N dias e sem projeto em aberto.
  FOR item IN SELECT u.id FROM pmo.users u
      WHERE cfg.user_days IS NOT NULL AND NOT u.active AND NOT u.is_break_glass AND u.anonymized_at IS NULL
        AND u.updated_at <= now() - make_interval(days => cfg.user_days)
        AND NOT EXISTS (SELECT 1 FROM pmo.projects p WHERE u.id IN (p.requester_user_id, p.owner_user_id, p.approver_user_id)
                          AND p.status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked'))
        AND NOT EXISTS (SELECT 1 FROM pmo.activities a JOIN pmo.projects p ON p.id = a.project_id
                         WHERE a.assignee_user_id = u.id AND a.removed_at IS NULL AND a.status <> 'done'
                           AND p.status IN ('in_progress', 'paused', 'blocked'))
      ORDER BY u.id LIMIT 100 FOR UPDATE LOOP
    UPDATE pmo.users SET subject = 'anon-' || item, display_name = 'Pessoa anonimizada ' || item,
      email = 'anon-' || item || '@anonimizado.invalid', password_hash = NULL, anonymized_at = now() WHERE id = item;
    DELETE FROM pmo.sessions WHERE user_id = item;
    DELETE FROM pmo.user_groups WHERE user_id = item;
    DELETE FROM pmo.notification_preferences WHERE user_id = item;
    DELETE FROM pmo.approver_substitutes WHERE item IN (approver_user_id, substitute_user_id);
    INSERT INTO pmo.security_events (event_type, result, detail) VALUES ('retention.anonymize', 'success',
      jsonb_build_object('by', 'system', 'kind', 'user', 'item_id', item::text, 'rule_days', cfg.user_days::text));
    total := total + 1;
  END LOOP;

  PERFORM set_config('pmo.anonymizing', '', true);
  RETURN total;
END;
$$;

ALTER TABLE pmo.projects DROP COLUMN anonymized_kinds;
ALTER TABLE pmo.users    DROP COLUMN anonymized_kinds;
ALTER TABLE pmo.retention_settings
  DROP CONSTRAINT retention_project_needs_kind,
  DROP CONSTRAINT retention_user_needs_kind,
  DROP COLUMN data_kinds;
