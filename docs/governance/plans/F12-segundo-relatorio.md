# F12: correções do segundo relatório de testes (2026-12-29)

**G1 aprovado pelo dono em 2026-12-29, com D1 = A e D2 = A** ("Sim, eu aprovo. Pode executar."). Pedido do dono em 2026-12-29: "Coloque ele na sua esteira de correções também", sobre o relatório de testes com a root e os seis usuários na 8080 (13 pontos, duas regras a confirmar e uma melhoria no login). **Código completo e G4 aprovado pelo dono em 2026-12-30.** Zona proibida: autorização (12.1) e login (12.3). Sem migração e sem biblioteca nova.

## O que o relatório repete
O teste foi feito na versão anterior à F11: o relatório ainda mostra o botão da Microsoft no login e a root aprovando o próprio pedido. Os pontos 1 a 10, o prazo da atividade depois do prazo do projeto e o botão da Microsoft já foram corrigidos na F11 (11.1 a 11.12), no ar na 8080 desde 2026-12-29 09:58. Nada a refazer; o dono confere pela seção 14 do roteiro.

## Entregas
| # | Problema | Causa no código | Correção |
| --- | --- | --- | --- |
| 12.1 | (11) Rascunho cancelado passa a ser visto por todos | `visibleSQL` (`access.go`) só protege o status `draft`. Cancelar muda o status, e o projeto aberto fica visível. Vale já no cancelamento, antes de arquivar | Rascunho cancelado mantém a visibilidade de rascunho: quem cadastrou, responsável, aprovador indicado e root. Reconhecido pelo histórico (`cancel_draft`). A regra é única: vale para listas, ficha, busca, CSV, painel e alertas |
| 12.2 | (12) Página da root oferece ações sempre recusadas | `admin_user_form.html` só esconde "Excluir". Além de "Desativar", o formulário de nome e e-mail também é sempre recusado | Página da root só de leitura, com a explicação. O servidor continua recusando |
| 12.3 | (13) Conta bloqueada por senha errada aparece como "Ativo" | `identity.User` não lê `locked_until`. O número da Visão geral não tem link | D1. Mostrar o bloqueio e até quando vai, na página e na lista; filtro "Bloqueados", com link na Visão geral |

## Decisões do dono
- **D1. Desbloqueio.** A (recomendada): botão "Desbloquear" na página do usuário, com a senha do administrador de novo e evento na trilha. Não vale para a própria conta nem para a root. B: só mostrar o bloqueio; ele acaba sozinho em 15 minutos.
- **D2. Ana e Bruno como substitutos um do outro.** A (recomendada): continuar aceitando. O substituto do substituto não decide, e ninguém decide pedido que cadastrou ou conduz. B: recusar; com só dois aprovadores, um deles ficaria sem substituto.

## Suposições
- S1. A 12.1 vale também para o pedido devolvido ou retirado que foi cancelado como rascunho. Pedido cancelado pelo aprovador enquanto aguardava continua visível, porque já tinha sido enviado.
- S2. A 12.1 vale na hora para os rascunhos já cancelados, inclusive os `TESTE-QA`.
- S3. Desbloquear só zera as falhas e o prazo do bloqueio. Não muda a senha nem o aplicativo autenticador.
- S4. A mensagem do login continua genérica: não diz que a conta está bloqueada.
- S5. Os projetos `TESTE-QA` e a mudança na carga de exemplo ficam como estão. `servicos.sh zerar-pmo` recria tudo, se o dono quiser.
- S6. Um commit por entrega, no ramo `fase-8`.

## Testes
Um teste que falha antes e passa depois para cada ponto; integração em PostgreSQL temporário; servidor real temporário com todos os perfis; telas mudadas em 7 tamanhos e 2 idiomas; gofmt, go vet e govulncheck.

No servidor real, percorrer também o que o relatório lista como não testado:
- Arquivos: importar CSV válido, conteúdo dos CSVs, evidência em ZIP e arquivo acima de 10 MB.
- Login: troca de senha, usuário com senha do sistema e aplicativo autenticador.
- Administração: fila do SIEM, regra do próprio acesso, criar grupo, salvar modelo e canal do Teams.
- Projeto: retirar pedido, trocar responsável e aprovador, remover atividade e comentário.
- Outros: modo TV, duas pessoas editando ao mesmo tempo e sessão de usuário desativado.

Ficam de fora: login real da Microsoft, teste de carga e auditoria de acessibilidade.

## Riscos
- 12.1: muda a regra única de acesso. Um erro esconde ou expõe projeto; por isso o teste cobre cada perfil em cada tela.
- 12.3: um administrador pode desbloquear uma conta sob ataque de senha. Controle: senha de novo, evento na trilha e novo bloqueio depois de cinco erros.
