# F10: corrigir, trocar aprovador, reabrir e duplicar projeto (2026-12-28)

**G1 e G3 aprovados pelo dono em 2026-12-28**: à pergunta de aprovação do plano e da migração, respondeu "D1: opção A / D2: opção A + Administrador". **G4 aprovado em 2026-12-28**, com o código completo na mesma data. Pedido do dono em 2026-12-28: "Pode ajustar todos eles", sobre as cinco lacunas apontadas antes dos testes. Zona proibida: autorização e migração 0023.

## Entregas
| # | O quê | Quem pode | Migração |
| --- | --- | --- | --- |
| 10.1 | **Devolver para correção:** quarta opção na decisão, ao lado de aprovar, reprovar e cancelar. O projeto volta a rascunho e pode ser enviado de novo | aprovador ou substituto, com motivo | 0023 |
| 10.2 | **Retirar pedido:** quem enviou traz o projeto de volta a rascunho, corrige (inclusive o aprovador) e reenvia | quem cadastrou | 0023 |
| 10.3 | **Trocar aprovador** de projeto aguardando, em andamento, pausado ou bloqueado | D1, com motivo | — |
| 10.4 | **Reabrir** projeto concluído, que volta a "Em andamento" | D2, com motivo | 0023 |
| 10.5 | **Duplicar** qualquer projeto que a pessoa pode ver, como rascunho dela | quem pode cadastrar projeto | — |

A root pode tudo, com a marca de sempre. Toda ação confere permissão e status no servidor, dentro da transação, e recusa se o projeto mudou enquanto a tela estava aberta.

## Decisões do dono
- **D1 = A. Quem troca o aprovador.** A (recomendada): o aprovador atual, o substituto ou um administrador. Cobre o aprovador que já saiu da empresa; o administrador já tem poder parecido hoje, ao definir substitutos. B: só o aprovador atual e o substituto; se ele saiu, só a root resolve. **Nas duas, quem cadastrou e o responsável nunca escolhem quem os avalia depois do envio**, mesmo que sejam administradores.
- **D2 = A, mais o administrador. Quem reabre.** A (recomendada): o responsável ou o aprovador. O aprovador é avisado. Cobre o responsável que já saiu. B: só o aprovador, porque reabrir retoma trabalho já encerrado.

## Suposições
- S1. Reprovado e Cancelado continuam definitivos. Para aproveitar um deles, usa-se Duplicar.
- S2. Devolvido ou retirado é rascunho comum: só quem cadastrou, o responsável, o aprovador e a root abrem (F7.5). O substituto deixa de ver até o reenvio; depois de devolver, ele volta para a tela Aprovações.
- S3. O motivo da devolução aparece em destaque no rascunho e fica no histórico. Quem cadastrou é avisado no resumo diário, como nas outras decisões. O reenvio avisa o aprovador na hora.
- S4. Retirar tem motivo opcional. Se a decisão sair antes, vale a decisão, e a retirada é recusada.
- S5. O histórico mostra que o rascunho foi alterado, mas não o antes e o depois de cada campo, como já é hoje.
- S6. O novo aprovador precisa do papel Aprovador, estar ativo e não ser quem cadastrou nem o responsável. Indicar a si mesmo segue a regra de autoatribuição (P5). O novo aprovador é avisado, e a aprovação já dada continua no nome de quem a deu.
- S7. Administrador não vê projeto restrito só por ser administrador (S2 da F8). Nesse caso, sem aprovador nem substituto, só a root troca.
- S14. O administrador reabre qualquer projeto concluído que ele possa ver; projeto restrito segue a S7. Trocar o aprovador pede a senha de novo (reautenticação), como a tela de substitutos; reabrir não pede.
- S8. Reabrir mantém a linha de base e o prazo. Se o prazo venceu, o projeto aparece em risco até o responsável mudá-lo. Projeto arquivado precisa ser desarquivado antes. O canal do Teams (simulado) também informa a reabertura.
- S9. Quem esperava pelo projeto reaberto volta a esperar. O aviso de impedimento resolvido não se repete na segunda conclusão.
- S10. Duplicar abre uma tela com título ("Cópia de ..."), prazo, responsável e aprovador para confirmar. Copia objetivo, perguntas de risco, detalhes, etapas, atividades, pesos e a marca de restrito.
- S11. Duplicar não copia: status, evidências, comentários, histórico, dependências, referências e lista de acesso. O histórico da cópia guarda o número do projeto de origem.
- S12. Na cópia, as datas das atividades andam o mesmo número de dias que o prazo final, nunca antes de hoje. Atividade de quem não pode mais recebê-la vai para o responsável, com aviso na tela.
- S13. As cinco na mesma sessão, um commit por entrega, como na F8.

## Eventos na trilha
`project.return`, `project.withdraw`, `project.change_approver`, `project.reopen` e `project.duplicate`, só com ids. As recusas também ficam registradas.

## Arquivos
`internal/project` (`rules.go`, `store.go`, `lifecycle.go`, `extras.go` e um novo `duplicate.go`), `internal/notify/notify.go`, `internal/audit`, `internal/web` (telas de decisão, ficha, edição e cópia; dois dicionários), `migrations/0023_*`, testes em cada pacote e em `internal/itest`, `docs/spec.md` (adendo que muda as §4 e §5) e `docs/governance/gate-log.md`. Sem biblioteca nova.

## Riscos
- Trocar o aprovador permite escolher alguém mais favorável. Mitigação: quem é avaliado não escolhe, motivo obrigatório, histórico e trilha.
- Reabrir retoma um projeto sem nova aprovação. Mitigação: motivo, aviso ao aprovador, que pode cancelar.
- A cópia de um projeto restrito pertence a quem copiou, que pode abri-la a todos antes de enviar. Mitigação: nasce restrita, o aprovador confere o acesso e a trilha registra a cópia.
- Autorização pede revisão por outra pessoa (G5).

## G3: migração 0023
Só troca a função que controla as mudanças de status, com duas transições novas. Não altera tabela nem dado. A função roda com o usuário da aplicação, como hoje.

Ensaiada em 2026-12-28 num PostgreSQL 18 temporário, já apagado, com as 22 migrações: ida, volta com schema idêntico e ida de novo. O banco aceitou devolver, reenviar, aprovar e reabrir. Recusou voltar a rascunho um projeto em andamento, reabrir arquivado, reprovado ou cancelado, e mudar a linha de base.

Ida (`0023_devolver_reabrir.up.sql`):

```sql
-- Migração 0023: devolver ou retirar um pedido e reabrir projeto concluído (plano F10).
-- Só troca a função das transições de status; nenhuma tabela e nenhum dado mudam.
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
```

Volta (`0023_devolver_reabrir.down.sql`):

```sql
-- Volta da 0023: a função fica idêntica à da 0003. Projeto já devolvido ou reaberto continua válido.
CREATE OR REPLACE FUNCTION pmo.check_project_transition() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.status = OLD.status THEN
    RETURN NEW;
  END IF;
  IF (OLD.status, NEW.status) IN (
       ('draft',            'pending_approval'),
       ('draft',            'cancelled'),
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
       ('blocked',          'cancelled')) THEN
    RETURN NEW;
  END IF;
  RAISE EXCEPTION 'transição de status % para % não permitida', OLD.status, NEW.status
    USING ERRCODE = 'check_violation';
END;
$$;
```

Rollback: `pg_dump` antes; depois `migrate down --to 22` com o código anterior. Nenhum dado se perde: projeto já devolvido continua rascunho e projeto já reaberto continua em andamento.

## Testes previstos
Cada ação por papel, com aceite e recusa; retirar e aprovar ao mesmo tempo, só um vence; tela desatualizada; devolver, corrigir, reenviar e aprovar; novo aprovador decide e o antigo não; aprovador igual a responsável ou solicitante; administrador que é responsável não troca; aprovador excluído; reabrir com prazo vencido, arquivado e com responsável excluído; cópia de projeto reprovado, restrito e fora do alcance (404); datas e pessoas da cópia; alertas sem repetição; telas em sete tamanhos e dois idiomas.
