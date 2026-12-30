# F14: pedido de prazo, aceite da entrega, trilha da root, dossiê e antivírus (2026-12-30)

**G1, G2 e G3 aprovados pelo dono em 2026-12-30, com D1 = A, D2 = A e D3 = A** ("Sim, pode executar"). Pedido do dono em 2026-12-30, com cinco itens. Zonas proibidas: autorização (14.1 e 14.2), sessão da root (14.3) e migrações 0024 a 0026. Biblioteca nova: `fpdf` (14.4). Os cinco itens na mesma sessão, um por vez e na ordem do pedido, porque o dono pediu assim.

## O que já existe e será reaproveitado
| Item | Já existe | Falta |
| --- | --- | --- |
| 14.1 | `ChangeDue` (troca na hora), linha de base, desvio, substituto, tela Aprovações, alerta `approval` | Pedido, decisão e retirada |
| 14.2 | Ação "Concluir", com justificativa quando há atividade aberta | Situação "Aguardando aceite", envio, decisão e retirada |
| 14.3 | `rootWriter` grava cada requisição da root com o resultado; trilha sem alteração nem exclusão no banco | As lacunas listadas em 14.3 |
| 14.4 | `/projetos/{id}/exportar` (página e CSV) | PDF único, aprovações, pedidos, itens removidos, rodapé |
| 14.5 | Tipo conferido pelo conteúdo, limite de 10 MB, SHA-256 | Toda a verificação de vírus |

## Entregas
**14.1 Pedido de alteração de prazo**
- Tabela única `project_requests` para prazo e aceite, com uma só regra de quem decide (`internal/project/requests.go`).
- O responsável (ou a root) pede em Editar projeto. Decidem o aprovador, o substituto ou a pessoa indicada; nunca quem pediu nem o responsável.
- O envio antigo, `POST /projetos/{id}/prazo`, passa a ser recusado e registrado. O pedido usa rota própria.
- O banco também recusa: o prazo de projeto aprovado só muda na mesma transação que aprova o pedido.
- Aviso na ficha, seção própria em Aprovações e alerta pelo mecanismo que já existe.

**14.2 Aceite da entrega**
- Situação nova `pending_acceptance`. "Concluir" vira "Enviar para aceite"; Em andamento não passa mais direto a Concluído, nem no banco.
- Entra em: filtros, painel, modo TV, CSVs, Início, resumo semanal, dependências e a trava de exclusão de usuário (`openDuties`).
- Quem decide vê a justificativa e a lista das atividades abertas.

**14.3 Trilha da root: lacunas encontradas no código**
| Lacuna | Correção |
| --- | --- |
| Ação que pede a senha de novo é desviada para `/reauth` e fica como "Sucesso", sem ter sido feita. O mesmo ocorre com a senha provisória | "Recusado", com o motivo |
| Recusa por regra com HTTP 409 (situação não permite) fica como "Falha" | "Recusado" |
| Formulário sem o token CSRF fica só como "Falha" e sem o evento da root | "Recusado", também no evento da root |
| Endereço inexistente e troca de idioma não geram evento | Passam a gerar |
| Senha vazia ou longa demais no login da root grava sem o ator: o filtro por pessoa não acha | Filtro "Somente a conta root", pela marca da root, na tela e no CSV |
| O item afetado só aparece dentro do endereço | Número do projeto e do item em campo próprio |

Um teste para cada tipo de evento da lista do pedido, mais um que procura senhas e tokens na trilha.

**14.4 Dossiê em PDF**
- `GET /projetos/{id}/exportar.pdf`, com o botão "Exportar dossiê" no projeto. Página e CSV continuam.
- Passa por `loadProject`, a regra única de acesso. Sem o evento na trilha, não há arquivo.
- Mesma leitura do histórico da tela, no idioma de quem gera.

**14.5 Antivírus**
- Pacote `internal/antivirus`, só com a biblioteca padrão, no protocolo do clamd (`INSTREAM` e `VERSION`).
- `PMO_CLAMAV_ADDR`: socket Unix ou endereço local (`127.0.0.1`, `::1`). Outro endereço é recusado ao subir. Sem a variável, o servidor sobe e o envio de arquivo é recusado; concluir só com comentário continua possível.
- Antes do clamd, o servidor abre o ZIP e recusa: senha, mais de 1.000 arquivos, mais de 3 níveis ou mais de 100 MB depois de aberto (bytes contados de verdade, não os declarados).
- Verificação antes da transação, com limite de 30 s. O banco não aceita arquivo novo sem resultado limpo.
- Tarefa do servidor verifica uma vez as evidências antigas. Tela Administração > Antivírus.

## Decisões do dono
- **D1. Quem é "a pessoa que aprovou o projeto".** A (recomendada): o aprovador que consta hoje no projeto, já com a troca de aprovador da F10. B: quem clicou em Aprovar, mesmo que tenha sido o substituto ou alguém já trocado.
- **D2. Outra pessoa indicada, em projeto restrito.** A (recomendada): só pode ser indicado quem já pode abrir o projeto. B: a indicação dá acesso enquanto o pedido estiver pendente; muda a regra única de acesso.
- **D3. PDF (Gate 2).** A (recomendada): `codeberg.org/go-pdf/fpdf` v0.12.0 e a fonte DejaVu Sans dentro do programa. B: escrever o gerador à mão, sem biblioteca; caracteres fora do alfabeto latino se perdem num documento de auditoria.

## Gate 2: `fpdf` v0.12.0
- Motivo: a biblioteca padrão do Go não gera PDF. Licença MIT. Repositório ativo no Codeberg (atualizado em 14/09/2026, não arquivado, 33 estrelas, 37 questões abertas). Versão de 18/05/2026. OSV em 30/12/2026: nenhuma vulnerabilidade conhecida.
- Nenhum pacote de terceiros entra no programa além dela (conferido com `go list -deps`). As dependências do `go.mod` dela são de subpacotes que não usamos.
- Ensaio: 17 páginas com acentos, seta e `<script>` como texto, "Página X de Y", 32 KB.
- Descartadas: `gofpdf` (sem versão desde 2019), `github.com/go-pdf/fpdf` (endereço antigo, parado em 2023), `pdfcpu` (voltada a alterar PDFs prontos).

## Suposições
- S1. A root continua decidindo pedidos de outras pessoas, com marca, como já decide os de início. Não decide o que ela pediu nem projeto que conduz.
- S2. Quem cadastrou o projeto também não decide, mesmo como substituto ou indicado: é a regra atual.
- S3. Prazo proposto: de hoje até 5 anos, como hoje. Se a data já passou na hora da decisão, só dá para recusar.
- S4. Cancelar o projeto encerra o pedido de prazo pendente, com registro. Enviar para aceite exige que não haja pedido de prazo pendente.
- S5. Aguardando aceite: nada muda no projeto, nem o cancelamento, o aprovador ou o responsável; antes, é preciso devolver ou retirar. Comentários e lista de acesso continuam.
- S6. Projeto reaberto precisa de novo aceite para concluir.
- S7. Tentativa recusada pelo servidor vai para a trilha. No histórico do projeto entram pedido, retirada e decisão, como já é hoje.
- S8. O nome do arquivo recusado vai para a trilha, porque o dono pediu. É **exceção** à regra atual, que só grava o número da evidência, já que o nome pode ter dado pessoal.
- S9. Evidência antiga ainda não verificada fica bloqueada até a verificação. ZIP antigo com senha ou acima dos limites também fica bloqueado, como "não verificável".
- S10. PDF com senha continua aceito: o pedido só trata de ZIP.
- S11. No dossiê, comentário removido aparece como removido, sem o texto, como na tela.

## Testes
Cada critério de aceite vira teste, pela tela e por envio direto. Integração em PostgreSQL temporário; EICAR gerado durante o teste. O teste com o clamd real usa `PMO_TEST_CLAMAV_ADDR` e aparece como SKIP sem ela; vou tentar rodá-lo com o ClamAV extraído numa pasta temporária, sem `sudo`. No fim: todos os testes, gofmt, go vet, govulncheck e as telas mudadas em 7 tamanhos e 2 idiomas.

## Riscos
- 14.1 e 14.2 mudam quem decide. Controle: uma regra só, repetida no banco.
- Aprovador ausente e sem substituto trava o pedido. Saída: retirar e pedir de novo, indicando outra pessoa.
- O clamd usa cerca de 1 GB ou mais de memória. Fora do ar, ninguém anexa arquivo.
- ClamAV só acha ameaça conhecida: resultado limpo não garante arquivo seguro.
- A trilha resiste à aplicação e à root, mas não a quem administra o PostgreSQL. Isso já era assim e depende do SIEM.

## Gate 3: SQL
Ensaiado em 2026-12-30 num PostgreSQL 18 temporário, com as migrações 0001 a 0023 aplicadas e três projetos fictícios: a ida não mudou os dados, a volta deixou o schema idêntico e as 13 tentativas indevidas foram recusadas pelo banco.

**Rollback:** `pg_dump` antes; `migrate down --to 23` só funciona em teste. A volta apaga pedidos e resultados de verificação (o histórico do projeto fica) e devolve a Em andamento quem aguardava aceite. Em produção, voltar é restaurar o `pg_dump`.

### 0024, ida
```sql
-- Migração 0024: pedidos sobre projeto aprovado: alteração de prazo e aceite da entrega (plano F14).
CREATE TABLE pmo.project_requests (
  id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id            bigint NOT NULL REFERENCES pmo.projects(id) ON DELETE RESTRICT,
  kind                  text NOT NULL CHECK (kind IN ('due', 'acceptance')),
  status                text NOT NULL DEFAULT 'pending'
                          CHECK (status IN ('pending', 'approved', 'refused', 'withdrawn', 'closed')),
  requested_by          bigint NOT NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  requested_break_glass boolean NOT NULL DEFAULT false,
  requested_at          timestamptz NOT NULL DEFAULT now(),
  extra_approver_id     bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,  -- outra pessoa indicada
  reason                text NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
  current_due           date NULL,
  proposed_due          date NULL,
  open_activities       integer NULL CHECK (open_activities >= 0),
  decided_by            bigint NULL REFERENCES pmo.users(id) ON DELETE RESTRICT,
  decided_break_glass   boolean NOT NULL DEFAULT false,
  as_substitute         boolean NOT NULL DEFAULT false,
  decided_at            timestamptz NULL,
  decision_reason       text NULL CHECK (char_length(decision_reason) BETWEEN 1 AND 1000),
  CONSTRAINT project_requests_due CHECK (kind <> 'due' OR (reason IS NOT NULL AND open_activities IS NULL
    AND current_due IS NOT NULL AND proposed_due IS NOT NULL AND proposed_due <> current_due)),
  CONSTRAINT project_requests_acceptance CHECK (kind <> 'acceptance' OR (open_activities IS NOT NULL
    AND current_due IS NULL AND proposed_due IS NULL AND (open_activities = 0 OR reason IS NOT NULL))),
  CONSTRAINT project_requests_extra CHECK (extra_approver_id <> requested_by),
  CONSTRAINT project_requests_closed CHECK ((status = 'pending') = (decided_at IS NULL)
    AND (status = 'pending') = (decided_by IS NULL)),
  CONSTRAINT project_requests_decision CHECK (status NOT IN ('approved', 'refused') OR decision_reason IS NOT NULL),
  -- Quem pede não decide, nem a root; só quem pediu retira.
  CONSTRAINT project_requests_sod CHECK (status NOT IN ('approved', 'refused') OR decided_by <> requested_by),
  CONSTRAINT project_requests_withdraw CHECK (status <> 'withdrawn' OR decided_by = requested_by)
);
CREATE UNIQUE INDEX project_requests_one_pending ON pmo.project_requests (project_id, kind) WHERE status = 'pending';
CREATE INDEX project_requests_project_idx ON pmo.project_requests (project_id, id);
CREATE INDEX project_requests_extra_idx ON pmo.project_requests (extra_approver_id) WHERE status = 'pending';

CREATE FUNCTION pmo.guard_project_request() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'pending' THEN
      RAISE EXCEPTION 'o pedido nasce pendente' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
  END IF;
  IF OLD.status <> 'pending' OR NEW.status = 'pending'
     OR (NEW.id, NEW.project_id, NEW.kind, NEW.requested_by, NEW.requested_break_glass, NEW.requested_at)
        IS DISTINCT FROM (OLD.id, OLD.project_id, OLD.kind, OLD.requested_by, OLD.requested_break_glass, OLD.requested_at)
     OR (NEW.extra_approver_id, NEW.reason, NEW.current_due, NEW.proposed_due, NEW.open_activities)
        IS DISTINCT FROM (OLD.extra_approver_id, OLD.reason, OLD.current_due, OLD.proposed_due, OLD.open_activities) THEN
    RAISE EXCEPTION 'pedido decidido não muda, e o conteúdo do pedido também não' USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF NEW.status IN ('approved', 'refused')
     AND NEW.decided_by = (SELECT owner_user_id FROM pmo.projects WHERE id = NEW.project_id) THEN
    RAISE EXCEPTION 'o responsável pelo projeto não decide o pedido' USING ERRCODE = 'insufficient_privilege';
  END IF;
  NEW.decided_at := now();
  RETURN NEW;
END;
$$;
CREATE TRIGGER project_requests_guard BEFORE INSERT OR UPDATE ON pmo.project_requests
  FOR EACH ROW EXECUTE FUNCTION pmo.guard_project_request();
CREATE TRIGGER project_requests_no_delete BEFORE DELETE ON pmo.project_requests
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER project_requests_no_truncate BEFORE TRUNCATE ON pmo.project_requests
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Depois da aprovação, o prazo só muda na mesma transação que aprova o pedido.
CREATE OR REPLACE FUNCTION pmo.guard_project_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.requester_user_id IS DISTINCT FROM OLD.requester_user_id
     OR NEW.created_at     IS DISTINCT FROM OLD.created_at
     OR (OLD.baseline_due_date IS NOT NULL
         AND NEW.baseline_due_date IS DISTINCT FROM OLD.baseline_due_date) THEN
    RAISE EXCEPTION 'solicitante, data de criação e linha de base não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  IF OLD.baseline_due_date IS NOT NULL AND NEW.due_date IS DISTINCT FROM OLD.due_date
     AND NOT EXISTS (SELECT 1 FROM pmo.project_requests r WHERE r.project_id = NEW.id AND r.kind = 'due'
       AND r.status = 'approved' AND r.decided_at = now() AND r.current_due = OLD.due_date AND r.proposed_due = NEW.due_date) THEN
    RAISE EXCEPTION 'o prazo de projeto aprovado só muda com pedido aprovado' USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;

GRANT SELECT, INSERT, UPDATE ON pmo.project_requests TO pmo_app;  -- sem DELETE
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pmo TO pmo_app;
```

### 0024, volta
```sql
-- Volta da 0024: a função fica idêntica à da 0003. Os pedidos somem da tabela; o histórico do projeto fica.
CREATE OR REPLACE FUNCTION pmo.guard_project_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.requester_user_id IS DISTINCT FROM OLD.requester_user_id
     OR NEW.created_at     IS DISTINCT FROM OLD.created_at
     OR (OLD.baseline_due_date IS NOT NULL
         AND NEW.baseline_due_date IS DISTINCT FROM OLD.baseline_due_date) THEN
    RAISE EXCEPTION 'solicitante, data de criação e linha de base não mudam'
      USING ERRCODE = 'insufficient_privilege';
  END IF;
  RETURN NEW;
END;
$$;
DROP TABLE pmo.project_requests;
DROP FUNCTION pmo.guard_project_request();
```

### 0025, ida
```sql
-- Migração 0025: situação "Aguardando aceite" (plano F14). Projetos já concluídos não mudam.
ALTER TABLE pmo.projects DROP CONSTRAINT projects_status_check;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_status_check
  CHECK (status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked', 'pending_acceptance',
                    'done', 'rejected', 'cancelled'));
ALTER TABLE pmo.projects DROP CONSTRAINT projects_baseline_after_approval;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_baseline_after_approval
  CHECK (status NOT IN ('in_progress', 'paused', 'blocked', 'pending_acceptance', 'done') OR baseline_due_date IS NOT NULL);
CREATE OR REPLACE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  -- Concluir exige o aceite aprovado na mesma transação.
  IF NEW.status = 'done' AND NOT EXISTS (SELECT 1 FROM pmo.project_requests r WHERE r.project_id = NEW.id
       AND r.kind = 'acceptance' AND r.status = 'approved' AND r.decided_at = now()) THEN
    RAISE EXCEPTION 'concluir o projeto exige o aceite da entrega' USING ERRCODE = 'check_violation';
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',              'pending_approval'),
       ('draft',              'cancelled'),
       ('pending_approval',   'draft'),
       ('pending_approval',   'in_progress'),
       ('pending_approval',   'rejected'),
       ('pending_approval',   'cancelled'),
       ('in_progress',        'paused'),
       ('in_progress',        'blocked'),
       ('in_progress',        'pending_acceptance'),  -- nova: enviado para aceite (sai in_progress -> done)
       ('in_progress',        'cancelled'),
       ('paused',             'in_progress'),
       ('paused',             'cancelled'),
       ('blocked',            'in_progress'),
       ('blocked',            'cancelled'),
       ('pending_acceptance', 'done'),                -- nova: aceito
       ('pending_acceptance', 'in_progress'),         -- nova: devolvido ou retirado
       ('done',               'in_progress')) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;
```

### 0025, volta
```sql
-- Volta da 0025: quem aguardava aceite volta a Em andamento, e o pedido de aceite é encerrado.
UPDATE pmo.project_requests SET status = 'closed', decided_by = requested_by WHERE kind = 'acceptance' AND status = 'pending';
UPDATE pmo.projects SET status = 'in_progress', updated_at = now() WHERE status = 'pending_acceptance';
CREATE OR REPLACE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',            'pending_approval'),
       ('draft',            'cancelled'),
       ('pending_approval', 'draft'),        -- nova: devolvido para correção ou retirado
       ('pending_approval', 'in_progress'),
       ('pending_approval', 'rejected'),
       ('pending_approval', 'cancelled'),
       ('in_progress',      'paused'),
       ('in_progress',      'blocked'),
       ('in_progress',      'done'),
       ('in_progress',      'cancelled'),
       ('paused',           'in_progress'),
       ('paused',           'cancelled'),
       ('blocked',          'in_progress'),
       ('blocked',          'cancelled'),
       ('done',             'in_progress')) THEN  -- nova: reaberto
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;
ALTER TABLE pmo.projects DROP CONSTRAINT projects_baseline_after_approval;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_baseline_after_approval
  CHECK (status NOT IN ('in_progress', 'paused', 'blocked', 'done') OR baseline_due_date IS NOT NULL);
ALTER TABLE pmo.projects DROP CONSTRAINT projects_status_check;
ALTER TABLE pmo.projects ADD CONSTRAINT projects_status_check
  CHECK (status IN ('draft', 'pending_approval', 'in_progress', 'paused', 'blocked', 'done', 'rejected', 'cancelled'));
```

### 0026, ida
```sql
-- Migração 0026: resultado da verificação de vírus das evidências (plano F14).
CREATE TABLE pmo.evidence_scans (
  evidence_id bigint PRIMARY KEY REFERENCES pmo.activity_evidence(id) ON DELETE RESTRICT,
  result      text NOT NULL CHECK (result IN ('clean', 'infected', 'unverifiable')),
  threat      text NULL CHECK (char_length(threat) BETWEEN 1 AND 200),   -- ameaça ou motivo; vazio = limpo
  engine      text NOT NULL CHECK (char_length(engine) BETWEEN 1 AND 200),  -- versão do ClamAV e das definições
  origin      text NOT NULL CHECK (origin IN ('upload', 'sweep')),
  scanned_at  timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT evidence_scans_threat CHECK ((result = 'clean') = (threat IS NULL)),
  CONSTRAINT evidence_scans_upload_clean CHECK (origin = 'sweep' OR result = 'clean')
);
CREATE TRIGGER evidence_scans_immutable BEFORE UPDATE OR DELETE ON pmo.evidence_scans
  FOR EACH ROW EXECUTE FUNCTION pmo.refuse_change();
CREATE TRIGGER evidence_scans_no_truncate BEFORE TRUNCATE ON pmo.evidence_scans
  FOR EACH STATEMENT EXECUTE FUNCTION pmo.refuse_change();

-- Barreira no banco: arquivo novo só fica gravado com a verificação limpa na mesma transação.
CREATE FUNCTION pmo.require_clean_scan() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pmo.evidence_scans WHERE evidence_id = NEW.id AND result = 'clean') THEN
    RAISE EXCEPTION 'arquivo de evidência sem verificação de vírus' USING ERRCODE = 'integrity_constraint_violation';
  END IF;
  RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER activity_evidence_require_scan AFTER INSERT ON pmo.activity_evidence
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.file_content IS NOT NULL)
  EXECUTE FUNCTION pmo.require_clean_scan();

GRANT SELECT, INSERT ON pmo.evidence_scans TO pmo_app;
```

### 0026, volta
```sql
-- Volta da 0026: os resultados das verificações somem; as evidências ficam.
DROP TRIGGER activity_evidence_require_scan ON pmo.activity_evidence;
DROP FUNCTION pmo.require_clean_scan();
DROP TABLE pmo.evidence_scans;
```
