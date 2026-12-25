-- Migração 0018: perguntas de risco do projeto (plano F7.4). NULL = ainda não respondida.
ALTER TABLE pmo.projects
  ADD COLUMN risk_data   boolean NULL,   -- envolve dado pessoal ou sigiloso
  ADD COLUMN risk_vendor boolean NULL,   -- envolve fornecedor ou sistema novo
  ADD COLUMN risk_access boolean NULL,   -- muda acesso, rede ou algo que não pode parar
  ADD CONSTRAINT projects_risk_all_or_none
    CHECK (num_nulls(risk_data, risk_vendor, risk_access) IN (0, 3));
