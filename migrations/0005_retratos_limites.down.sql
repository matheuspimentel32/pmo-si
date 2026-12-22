-- Volta da 0005. Apaga os retratos e os limites (só PMO_ENV=test).
DROP TABLE pmo.health_settings;
DROP TABLE pmo.project_snapshots;
DROP FUNCTION pmo.guard_snapshot_update();
