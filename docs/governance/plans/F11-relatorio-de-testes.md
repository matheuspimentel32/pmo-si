# F11: correções do relatório de testes (2026-12-29)

**G1 aprovado pelo dono em 2026-12-29** ("Aprovo"), com as opções recomendadas: D1 a D4 = A. **Código completo e G4 aprovado pelo dono em 2026-12-29.** Pedido do dono em 2026-12-29: "corrija de acordo com o relatório", sobre o relatório de testes feito com a conta root na 8080 (dez pontos, uma regra a confirmar e uma melhoria no login). Zona proibida: autorização (11.1), registro de acesso negado (11.2) e tela de login (11.11). Sem migração e sem biblioteca nova.

## Entregas
| # | Problema | Causa no código | Correção |
| --- | --- | --- | --- |
| 11.1 | Root aprova o projeto que cadastrou | Não é defeito: `checkDecision` libera o root por decisão do dono em 2026-12-20 ("Sim, letra B", spec) | D1 |
| 11.2 | Acesso negado aparece como "Sucesso" | O evento do root (`breakglass.request`) é gravado antes de a ação rodar, sempre como sucesso. Além disso, `editablePlan` nega sem gravar nada, **para qualquer pessoa**, embora a tela diga "A tentativa foi registrada". O contador só conta `access.denied` | Gravar o evento quando o resultado já é conhecido e antes de a resposta sair: 403 = Recusado, outro erro = Falha. Se a gravação falhar, a pessoa recebe erro. `editablePlan` passa a gravar `access.denied`. O contador soma toda recusa, sem contar duas vezes a do root, e o link abre a mesma lista |
| 11.3 | Aprovador sem o alerta "Aprovação pendente" | Não depende da root: o alerta só nasce na varredura de 5 em 5 minutos, e só se o pedido ainda aguarda. Decidido antes disso, nunca é gerado | Gerar no envio e na troca de aprovador. A varredura continua como garantia; a chave de repetição impede o alerta em dobro |
| 11.4 | Projeto sem atividade é enviado e aprovado | `readyToSubmit` não olha o plano | D2 |
| 11.5 | Atividade concluída com dependência pendente | `SetActivityStatus` não olha as dependências | D3 |
| 11.6 | Dado pessoal = Sim com "Não se aplica" em Dados e privacidade | `checkComplete` aceita "Não se aplica" em qualquer seção | Com Sim em dado pessoal ou sigiloso, a seção exige texto no envio |
| 11.7 | Filtro inválido mostra a lista completa | `listFilter` troca valor inválido por "todos" | Aviso "Filtro inválido", sem lista, em Projetos e Arquivados. O CSV é recusado |
| 11.8 | Erro de formulário sem aviso no topo | As mensagens ficam só ao lado dos campos | Resumo no topo, com link para cada campo, nos formulários de projeto e de atividade |
| 11.9 | Duas etapas com o mesmo nome | Só a importação confere | Recusar ao criar e ao renomear, sem diferenciar maiúsculas. As repetidas que já existem ficam |
| 11.10 | Alerta em português com a tela em inglês | O idioma já é por destinatário (Meus alertas), e a tela mostra o texto como seria enviado | As telas de alerta seguem o idioma de quem lê e informam o idioma do envio |
| 11.11 | Botão da Microsoft sem SSO configurado | Decisão da 1.1 para o modo simulado | Ocultar o botão e o "ou" no modo simulado |
| 11.12 | Atividade com prazo depois do prazo do projeto e saúde "No prazo" | A saúde não compara os dois prazos | D4 |

## Decisões do dono (D1 a D4 = A)
- **D1. Root e o próprio pedido.** A (recomendada): a root não decide pedido que ela mesma cadastrou, como qualquer pessoa; continua decidindo os dos outros. Restringe a decisão de 2026-12-20. B: manter a exceção, com registro crítico e aviso ao aprovador indicado; o registro crítico exige migração (G3).
- **D2. Projeto sem atividades.** A (recomendada): exigir ao menos uma atividade no envio. O botão de enviar sai da tela de projeto novo, porque ali ainda não há atividades. B: só avisar o aprovador.
- **D3. Dependência pendente.** A (recomendada): concluir pede uma justificativa própria, que fica no histórico, e a tela lista o que está pendente. B: bloquear até resolver; o responsável pela atividade pode ficar parado, porque só quem monta o plano mexe na dependência.
- **D4. Atividade depois do prazo do projeto.** A (recomendada): continuar aceitando e mudar a saúde para "Atenção", com o motivo. B: deixar como está.

## Suposições
- S1. Na 11.1, a recusa vale para aprovar, devolver, reprovar e cancelar. A root ainda pode retirar o próprio pedido.
- S2. Pedidos já enviados não são reavaliados pelas regras novas (11.4 e 11.6).
- S3. Na 11.5, vale para dependência de atividade, projeto ou item externo, inclusive a que perdeu o item esperado. O título de projeto restrito não aparece.
- S4. Na 11.6, só a seção Dados e privacidade; as outras duas perguntas seguem como hoje.
- S5. Eventos antigos da trilha não mudam: ela é imutável. O contador novo já conta as recusas dos últimos 7 dias.
- S6. Os cinco projetos `TESTE-QA` ficam como estão. Excluir projeto não faz parte da spec.
- S7. Uma sessão, um commit por entrega, no ramo `fase-8`.

## Testes
Um teste que falha antes e passa depois para cada ponto; integração em PostgreSQL temporário; fluxo num servidor real temporário com root, solicitante, responsável, aprovador, leitor e administrador, porque o relatório só cobriu a root; medição das telas mudadas em 7 tamanhos e 2 idiomas; gofmt, go vet e govulncheck.

## Riscos
- 11.1: numa instalação só com a root, nenhum projeto dela é aprovado até existir um aprovador ativo.
- 11.2: o evento passa a ser gravado depois da ação. A mudança no projeto já tem histórico próprio na mesma transação, com a marca da root. Se a gravação do evento falhar, a ação pode já ter ocorrido, e a falha vai para o log do servidor.
- 11.4: muda o hábito de cadastrar e enviar numa tela só.
