# Plano da Fase 6: ficha completa, edição, evidência, exportação e importação

Status: **G1 aprovado em 2026-12-25** (D1 a D5 = A; "Eu aprovo todo o planejamento [...] vá até o fim sem minha aprovação"). O G3 da 0015 e da 0016 seguiu por essa autorização, sem o dono ter lido o SQL. **Código completo; G4 aprovado em 2026-12-25.**

## 1. O que já existe hoje

| Pedido | Situação |
| --- | --- |
| Aprovar projeto | Existe só no menu Aprovações, para o aprovador indicado ou o substituto. A ficha não tem botão |
| Editar atividade | Existe como "Editar", só para o responsável pelo projeto e só depois da aprovação. Título e objetivo não mudam depois do rascunho |
| Cadastrar atividades | Só na ficha, depois da aprovação (decisão D1=A da 1.4). O Novo projeto não avisa |
| Detalhes técnicos, evidência, importação | Não existem |
| Exportar | Só listas gerais em CSV, não um projeto completo |

## 2. Funcionalidades

### 6.1 Edição, aprovação na ficha e atividades no rascunho (zona proibida: autorização; sem migração prevista)
- Lápis (SVG próprio, com texto acessível) no topo da ficha e em cada etapa e atividade, para quem pode editar.
- Depois da aprovação, o lápis do topo reúne título, objetivo, responsável, prazo e ticket. As regras atuais de prazo e responsável continuam, com motivo.
- Botões Aprovar, Reprovar e Cancelar na ficha, com a mesma regra de servidor da tela Aprovações (`checkDecision`, sem mudança).
- Novo projeto: botão "Salvar e cadastrar atividades" leva à ficha do rascunho, já com etapas, modelos e atividades. O aprovador vê o plano antes de decidir.
- Tabela de Usuários vira cartões no celular (defeito visto na prévia de 2026-12-25).

### 6.2 Detalhes do projeto (migração 0015)
Seções, nesta ordem, cada uma com texto ou a marca "Não se aplica":
1. Escopo e entregas
2. Arquitetura
3. Fornecedores e integrações
4. Dados e privacidade
5. Autenticação e acessos
6. Trilha de auditoria
7. Backup e restauração
8. Continuidade de negócios
9. Riscos conhecidos

Cada mudança depois da aprovação entra no histórico. A tela avisa para não escrever senhas nem segredos.

### 6.3 Evidência na conclusão da atividade (migração 0016)
- Concluir exige pelo menos um: comentário, PDF ou ZIP. O arquivo é opcional.
- Evidência não é alterada nem apagada. Reabrir a atividade mantém a antiga; concluir de novo pede outra.
- Controles: até 10 MB; tipo conferido pelo conteúdo, não só pela extensão; ZIP nunca é aberto pelo servidor; entrega sempre como download, com `nosniff`; nome do arquivo tratado como texto; SHA-256 gravado; envio e download viram evento.

### 6.4 Exportar o projeto (sem migração)
- Todas as informações: dados, detalhes, saúde, etapas, atividades, dependências, evidências (comentário, nome e SHA-256 do arquivo) e histórico. Cada exportação vira evento.

### 6.5 Importar projeto por CSV (depende da 6.1 e da 6.2)
- Um projeto por arquivo, com modelo para baixar. Pessoas identificadas pelo e-mail.
- Primeiro uma conferência com os erros por linha; só depois a confirmação. Grava tudo ou nada.
- Entra sempre como rascunho de quem importou, segue o fluxo normal de aprovação e não importa status, histórico nem evidência.
- Limites: 1 MB, 50 etapas e 500 atividades (os da 1.4).

## 3. Decisões do dono

- **D1 (6.1). Quem monta o plano no rascunho.** A (recomendada): quem cadastrou o projeto; enquanto aguarda aprovação ninguém altera; depois da aprovação, o responsável, como hoje. B: manter só depois da aprovação e apenas avisar no Novo projeto.
- **D2 (6.1). Título e objetivo depois da aprovação.** A (recomendada): o responsável pode mudar, com motivo e registro do antes e depois. B: ficam travados.
- **D3 (6.2). Preenchimento dos detalhes.** A (recomendada): o rascunho pode ser salvo incompleto, mas para enviar à aprovação cada seção precisa de texto ou "Não se aplica". Muda a spec §1, que pede só 5 campos obrigatórios. B: tudo opcional, com aviso do que falta.
- **D4 (6.3). Onde guardar o arquivo.** A (recomendada): no PostgreSQL, dentro do mesmo backup e das mesmas permissões; o banco cresce. B: em pasta no servidor, com backup separado.
- **D5 (6.4). Formato.** A (recomendada): página pronta para imprimir ou salvar em PDF pelo navegador, mais CSV. Sem biblioteca nova. B: só CSV.

## 4. Suposições

- S1. "Editar" continua restrito ao responsável pelo projeto (e ao root). O gestor que só aprova não edita.
- S2. Projeto concluído, cancelado, reprovado ou arquivado não é editado.
- S3. Atividades já concluídas antes da 6.3 ficam sem evidência e aparecem assim.
- S4. Projetos já aprovados antes da 6.2 aparecem com os detalhes "não informado", sem travar nada.
- S5. Atividade de rascunho não gera alerta, não entra em Meus itens nem na saúde. Essas consultas já filtram por projeto aprovado.

## 5. Riscos

- A 6.1 amplia quem grava etapas e atividades: exige testes de recusa por papel e por status.
- A 6.3 é a primeira entrada de arquivos no sistema. Não há antivírus: um arquivo malicioso pode ser guardado e baixado por um colega. Rever no G5.
- Evidência e detalhes podem trazer dado real ou sensível, e todos os usuários veem todos os projetos (spec §9). No teste, só dados sintéticos.
- Evidência que não se apaga conflita com um eventual pedido de exclusão (LGPD). Rever no G5.

## 6. Testes e rollback

- Unitários para regras, validação e leitura do CSV; integração para gravação, recusas e corrida; telas nos 7 tamanhos e nos dois idiomas.
- 6.1, 6.4 e 6.5: reverter o commit. 6.2 e 6.3: também a volta da migração, que perde detalhes e evidências; fora do teste, só com backup.

## 7. Decisões tomadas durante o código (por delegação)

- S6. Dependência entre atividades só depois da aprovação: no rascunho o item esperado ainda pode mudar.
- S7. No envio para aprovação, o sistema confere de novo se quem recebeu atividade ainda pode recebê-la. Quem tem atividade num pedido aguardando não pode ser excluído (muda a regra da F4.2).
- S8. Título, objetivo e detalhes são salvos juntos, com um motivo só. Os textos antes e depois ficam em `project_text_changes`, porque não cabem no histórico. Se outra pessoa editou no meio do caminho, a gravação é recusada.
- S9. O banco também recusa concluir atividade sem evidência (gatilho da 0016).
- S10. Projeto pausado, bloqueado ou encerrado continua podendo ser exportado, por quem pode vê-lo. O CSV e a página trazem o nome e o SHA-256 da evidência, não o arquivo.
- S11. O corpo do POST continua em 64 KB, exceto: textos do projeto (600 KB), evidência (10 MB) e importação (2 MB). O limite maior de tempo só vale depois do login.
- S12. Na importação, a etapa citada só na atividade é criada. Datas em AAAA-MM-DD ou DD/MM/AAAA.

## 8. SQL do G3

- 0015: tabelas `project_details` (sem DELETE) e `project_text_changes` (imutável).
- 0016: tabela `activity_evidence` (imutável, até 10 MB) e o gatilho que exige evidência ao concluir.
- Ensaio: atualização sobre banco com dados da 0014 sem mudar os projetos; a volta devolve o schema idêntico.
- Rollback: `pmo-si migrate down --to 14 --confirm-destroy` (só em teste). Perde detalhes, textos antigos e evidências.
