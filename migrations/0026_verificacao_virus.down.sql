-- Volta da 0026: os resultados das verificações somem; as evidências ficam.
DROP TRIGGER activity_evidence_require_scan ON pmo.activity_evidence;
DROP FUNCTION pmo.require_clean_scan();
DROP TABLE pmo.evidence_scans;
