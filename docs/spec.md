# Projeto PMO SI: gestão de projetos da Segurança da Informação

> Cole este texto no Claude Code depois de rodar `/baseline-governanca-ia` e informar o nome `pmo-si`.
> O baseline é o piso. Este documento só acrescenta requisitos. Se algo aqui conflitar com o baseline, pare e me pergunte.

## 1. O que construir
Um sistema web para a equipe de Segurança da Informação registrar, aprovar e acompanhar projetos. Ele responde a estas perguntas sem ninguém precisar perguntar a outra pessoa:
- Quais projetos existem e quem aprovou cada um?
- Qual está parado, atrasado ou adiantado?
- O que está travando e quem está com a bola?
- O que é responsabilidade de cada pessoa esta semana?

Problema de origem: projetos são criados e não registrados. Fica difícil controlar o andamento e as dependências.

**Princípio acima de todos: simplicidade de uso.** Se uma tela exigir treinamento, ela está errada.
- Cadastro de projeto com 5 campos obrigatórios: título, objetivo, responsável, aprovador, prazo final.
- Todo o resto é opcional.
- Quem abre o sistema vê primeiro o que é seu.
- Poucos status e poucos cliques.

## 2. Ambiente e dados
- Ambiente pessoal de teste. Somente dados sintéticos: pessoas, projetos e e-mails fictícios.
- Nenhum dado, nome, logotipo ou credencial da empresa.
- Crie uma carga de dados sintéticos de exemplo (seed) com cerca de 6 usuários, 3 grupos e 8 projetos em estados variados, para que eu veja o sistema funcionando.
- O sistema nunca vai para a empresa sem o Gate 5.

## 3. Navegação
Menu lateral esquerdo fixo. Em tela pequena, ele vira menu recolhível. Abas:
1. **Início:** três blocos: minhas pendências, projetos em risco ou parados, aprovações aguardando.
2. **Meus itens:** minhas atividades agrupadas em atrasadas, esta semana e depois.
3. **Novo projeto.**
4. **Projetos em andamento:** lista com filtros por status, responsável e saúde.
5. **Aprovações:** aparece só para quem tem o papel de aprovador.
6. **Arquivados.**
7. **Painel da equipe:** visão do portfólio, com modo TV para reunião (fonte maior, atualização automática, sem menus).
8. **Administração:** usuários, grupos, papéis e parâmetros. Só administrador.

## 4. Ciclo de vida do projeto
- **Fluxo:** Rascunho → Aguardando aprovação → Em andamento ⇄ Pausado ou Bloqueado → Concluído.
- **Saídas:** Reprovado e Cancelado.
- **Voltas** (adendo de 2026-12-28): Aguardando aprovação → Rascunho, quando o pedido é devolvido ou retirado; Concluído → Em andamento, quando o projeto é reaberto. Reprovado e Cancelado são definitivos.
- **Arquivado não é status.** É uma marca que tira o projeto da lista ativa.
  - Só projeto Concluído, Reprovado ou Cancelado pode ser arquivado.
  - O arquivamento é reversível.
- **Motivo obrigatório** em: reprovar, devolver, cancelar, pausar, bloquear, reabrir e trocar o aprovador ou o responsável.
- **Mudança de prazo após a aprovação** exige justificativa. O sistema guarda a data original (linha de base) e mostra quanto o prazo escorregou.
- **Histórico imutável** de cada mudança: quem, o quê, quando e o motivo. Nada é apagado.

## 5. Alçada de aprovação
- Cada projeto tem **um aprovador**, escolhido no cadastro.
- **Separação de funções aplicada no servidor, não só na tela:** quem solicita não aprova o próprio projeto. Se o solicitante for também o aprovador indicado, o sistema recusa.
- O aprovador pode aprovar, devolver para correção, reprovar ou cancelar, sempre com motivo.
- **Troca de aprovador** (adendo de 2026-12-28): pelo aprovador, pelo substituto ou por um administrador. Quem cadastrou e o responsável nunca escolhem quem os avalia depois do envio.
- **Substituto:** cada aprovador pode ter um substituto cadastrado. Sem substituto, o pedido fica parado e gera alerta.
- Ser administrador **não** dá poder de aprovar.
- Níveis de aprovação por porte ou impacto ficam fora da v1, mas o modelo de dados não deve impedir essa evolução.

## 6. Etapas, atividades e dependências
- Projeto → etapas → atividades.
- **Atividade:** título, responsável, prazo, status (A fazer, Em andamento, Bloqueada, Concluída) e peso opcional (padrão 1).
- **Quem cria atividades:** só o responsável pelo projeto. Os membros atualizam as próprias.
- **Dependências:** uma atividade pode ser bloqueada por outra atividade, por outro projeto ou por algo externo (área ou fornecedor).
  - Toda dependência tem o nome do responsável por resolvê-la.
  - Crie uma visão "Impedimentos".
  - Evite dependência circular (valide no servidor).
- **Referência é opcional**, no projeto e na atividade: texto livre de até 200 caracteres (número de chamado, endereço ou observação). Endereço `https://` é exibido como link. (Adendo de 2026-12-27; antes era o ticket do Jira.)
  - Sem integração automática na v1, pois ela exigiria credencial e dependência extra.
- **Modelos de projeto:** conjuntos padrão de etapas para acelerar o cadastro. Só a partir da Fase 2.

## 7. Acompanhamento e saúde
- **Burn-up como padrão** (linha de escopo e linha de realizado, comparadas com a planejada). Burn-down é opção por projeto.
- **Unidade:** número de atividades, com peso opcional. Não use horas, para não virar sistema de apontamento.
- **Planejado:** soma dos pesos das atividades com prazo até a data, dividida pelo total. **Realizado:** peso das concluídas dividido pelo total.
- Guarde um **retrato diário** (snapshot) por projeto, para o gráfico ter histórico mesmo que o escopo mude.
- **Saúde calculada automaticamente e mostrada com texto e ícone, nunca só por cor:**
  - Verde: no ritmo.
  - Amarelo: realizado abaixo do planejado além de uma tolerância, ou atividade vencendo em até 2 dias sem início, ou atividade não concluída com prazo depois do prazo final do projeto (adendo de 2026-12-29).
  - Vermelho: atividade atrasada ou prazo final vencido.
  - **Parado:** projeto Em andamento sem nenhuma atualização há **7 dias** (parâmetro ajustável).
- Estas regras são uma proposta minha. Na proposta do G0, mostre-as de forma clara e eu ajusto.

## 8. Alertas por e-mail e Teams
- **Eventos:** atividade atribuída, vence em 2 dias, venceu, aprovação pendente, decisão para o solicitante, projeto parado e bloqueio liberado.
- **Contra o ruído:**
  - Resumo diário por pessoa.
  - Envio imediato só para aprovação pendente e bloqueio.
  - Cada pessoa escolhe os canais dela.
  - Resumo semanal para a gestão.
- O e-mail traz link direto para o item.
- **Teams na v1:** mensagem no canal da equipe. Mensagem individual fica para depois.
- **Neste ambiente de teste, os alertas rodam em modo simulação:**
  - Cada alerta é gravado numa tabela de saída (outbox), visível numa tela da Administração.
  - Nada é enviado de verdade.
  - O envio real (SMTP e Teams) fica atrás de uma interface bem definida e só entra no Gate 5.
  - Nenhum segredo ou credencial no repositório.

## 9. Acesso e papéis
Siga o baseline (SSO com RBAC por grupo, break glass). Para este projeto:
- **Papéis:** Membro, Responsável pelo projeto, Aprovador, Leitor e Administrador.
- **Visibilidade:** todos os usuários autenticados veem todos os projetos. Projetos restritos ficam fora da v1, mas o modelo de dados não deve impedir.
- A permissão é verificada no servidor em toda operação.
- No ambiente de teste não há provedor de identidade real. **Proponha no G0** a forma de simular: usuários e grupos sintéticos mapeados para papéis, mais a conta local root como break glass. A camada de autenticação deve poder trocar para SSO real depois.

## 10. Interface
Siga o baseline §7.1. Resumo do que é exigido:
- Botão no canto superior direito para Português (Brasil) e English (US), com as bandeiras desenhadas em SVG (nada de emoji de bandeira).
- Favicon original, sem logotipo de terceiros ou da empresa.
- Layout responsivo, verificado em 390x844, 844x390, 768x1024, 1024x768, 1366x768, 1920x1080, 2560x1440 e modo TV 1920x1080.
- Datas, números e fusos pelo `Intl`. Texto sempre tratado como texto, nunca como HTML.
- Menu lateral esquerdo, navegável por teclado, alvos de toque de no mínimo 44 px.

## 11. Fora da v1
- Horas e custos.
- Gantt completo.
- Integração bidirecional com o Jira.
- Aprovação em vários níveis.
- Projetos restritos.
- Mensagens individuais no Teams.

## 12. Fases (cada fase passa pelos gates do baseline)
**Fase 1: núcleo.**
1. Login simulado, papéis e grupos.
2. Cadastro de projeto e aprovação (com separação de funções no servidor).
3. Lista de projetos em andamento e ficha do projeto.
4. Etapas e atividades.
5. Meus itens e Início.
6. Histórico imutável e saúde automática.
7. Internacionalização, favicon e responsividade.

**Fase 2: acompanhamento e alertas.**
1. Burn-up e burn-down, com retrato diário.
2. Dependências e a visão "O que está travando".
3. Alertas por e-mail em modo simulação, resumos e preferências.
4. Modelos de projeto.

**Fase 3: visão da equipe.**
1. Painel da equipe e modo TV.
2. Alertas do canal do Teams (simulação).
3. Relatórios em CSV.
4. Link do Jira.

## 13. Como quero que você conduza
1. Registre este texto em `docs/spec.md`.
2. **Faça o Gate 0 agora:** preencha a ficha de risco e impacto, o checklist OWASP e proponha linguagem e framework com o mínimo de dependências. **Não escreva código antes da minha aprovação.**
3. No G0, pergunte as decisões das lacunas do baseline (backup e restauração, gestão de vulnerabilidades, ciclo de vida dos dados, monitoramento e resposta a incidentes). Faça uma pergunta por vez, porque posso estar no celular.
4. Trabalhe uma funcionalidade por sessão, na ordem das fases, cada uma com plano (G1), dependências (G2), esquema do banco (G3) e revisão do diff (G4).
5. Marque como **suposição** tudo que você decidir sem eu ter dito.
6. Ao final de cada funcionalidade, me diga em poucas linhas o que ficou pronto e o que falta.

## Adendos do dono (durante o G0)
- 2026-12-20: "Sobre retenção e descarte, permita configurar isso no painel de administração da aplicação com opções a partir de 1 dia. Lembre-se colocar MFA para ações críticas como essa"
- 2026-12-20: "Então podemos anonimizar, desde que fique registrado nos logs que foi anonimizado automaticamente pelo sistema"
- 2026-12-22 (**substitui as duas linhas acima**): "quando a gente excluir um usuário, ele vai ser excluído por completo, menos os logs dele. [...] não vai mais aparecer nome, e-mail, nem nada. [...] não precisa ter nenhum campo [...] para retenção de dados pessoais". Plano: F4.2
- 2026-12-20: "Não respondi sobre MFA. No ambiente de teste, peça a senha de usuário novamente. Lembre de configurar timeout na aplicação após 30min. Sobre a pergunta 4, considere a opção B. Configure a possibilidade de integração com SIEM e configuração de quais logs serão enviados para o SIEM"
- 2026-12-20 (sobre modo TV x timeout de 30 min): "Verdade, deixe o timeout de fora."
- 2026-12-20 (separação de funções): opção A escolhida: solicitante é quem cadastrou o projeto; nem quem cadastra nem o responsável indicado pode ser o aprovador.
- 2026-12-20 (stack): "O que você acha mais adequado. Pode escolher" — escolhido Go + pgx.

## Adendos do dono (G1 da funcionalidade 1.1)
- 2026-12-20 (break glass): "Ninguém pode apagar esse root. Ele tem propriedade sobre tudo no sistema. Opção A" — as permissões do root ficam fixas no código, sem depender de grupos, e o root não pode ser apagado.
- 2026-12-20 (root e aprovação): "Sim, letra B": o root pode tudo, inclusive aprovar projetos. É uma exceção à §5 (separação de funções), válida só para o root. Cada uso fica no log e no histórico do projeto. **Restringida em 2026-12-29:** o root não decide o pedido que ele mesmo cadastrou (adendo da F11).
- 2026-12-20 (escopo da 1.1): "Pode ser a letra A": a 1.1 traz só a consulta de acessos. A edição de usuários, grupos e papéis vira a funcionalidade 1.1b, logo em seguida.

## Adendo do dono: eficiência de tokens (2026-12-20)
- Ao fechar cada funcionalidade, gravar a passagem de bastão no gate-log e sugerir /clear.
- Em sessão nova, ler só o CLAUDE.md, o gate-log e o plano da funcionalidade.
- Sugerir o modelo adequado a cada gate; a troca de modelo fica com o dono.

## Adendo do dono: ficha, evidência, exportação e importação (2026-12-25)
Depois de ver a prévia das telas. Plano: F6.
- "Dentro de um projeto em andamento, quero que tenha um lápis para eu poder editar as atividades, responsáveis e etc"
- "Eu não vi o botão de aprovar projeto"
- "Falta mais detalhes além do objetivo, como Detalhes de arquitetura, Detalhes de autenticação, Detalhes de continuidade de negócios, Detalhes de backup, Detalhes de trilha de auditoria, etc. tudo isso em ordem condizente para preenchimento. Pode ser N/A se for o caso"
- "Deve ser possível exportar o status de cada projeto com todas as informações dele"
- "A conclusão de cada atividade precisa ter uma evidência, seja ela um PDF ou um zip ou um comentário. O arquivo de evidência não é obrigatório"
- "Eu não identifiquei dentro de novo projeto como faz para cadastrar as atividades dele. Poderia ter uma opção para importar um projeto, sendo import de arquivo CSV estruturado"
- Decisões do mesmo dia (D1 a D5 = A): as seções de detalhes são obrigatórias para enviar à aprovação, com texto ou "Não se aplica" (**muda a §1**, que pedia só 5 campos; eles continuam bastando para o rascunho); quem cadastra monta as atividades no rascunho (**muda a §6**); concluir atividade exige evidência.

## Adendo do dono: rascunho restrito e detalhes conforme o risco (2026-12-25)
Planos: F7.5 e F7.4.
- Rascunho só abre para quem cadastrou, o responsável, o aprovador indicado e o root; o substituto só depois do envio.
- Três perguntas de sim ou não. Tudo "não": as seções de detalhes são opcionais. Algum "sim": são obrigatórias no envio (**muda a D3 da F6**, que as exigia sempre).

## Adendo do dono: retorno do teste (2026-12-27)
Plano: F8. Depois de testar com a conta root.
- Cada projeto é aberto a todos ou restrito a poucas pessoas. Quem cadastra define e o aprovador confere e pode mudar (**muda a §9**, "todos veem todos", e a §11). Pessoas ou grupos são adicionados com o nível "acompanhar" ou "acompanhar e comentar". Depois da aprovação, mudam o acesso o responsável e o aprovador.
- O ticket do Jira vira "Referência", "um texto livre, só isso" (**muda as §6, §11 e §12**).
- Administração com submenu por assunto e visão geral; trilha de auditoria conforme a OWASP, com IP de origem.
- Início com os projetos da pessoa: status, saúde e gráfico ao expandir.
- Textos formais em todo o sistema.
- Só a conta root troca a senha no sistema; as demais pessoas usam a senha da Microsoft.

## Adendo do dono: usuários locais (2026-12-27)
Plano: F9, aprovado em 2026-12-27.
- "Quero que para uma empresa que não tem SSO [...] seja criado usuários dentro do próprio sistema [...] E quando ativar o SSO, esses usuários não vão mais funcionar" (**muda a §9** e a última linha do adendo anterior).
- Ao desligar o SSO, os usuários locais voltam a entrar. MFA obrigatório para eles.

## Adendo do dono: corrigir, trocar aprovador, reabrir e duplicar (2026-12-28)
Plano: F10, aprovado em 2026-12-28. "Pode ajustar todos eles", sobre cinco lacunas apontadas antes dos testes (**muda as §4 e §5**).
- O aprovador ou o substituto devolve o pedido para correção, com motivo. O projeto volta a rascunho e pode ser reenviado.
- Quem cadastrou retira o pedido enquanto ele aguarda.
- O aprovador, o substituto ou um administrador troca o aprovador, com motivo e confirmação de identidade (D1 = A).
- O responsável, o aprovador, o substituto ou um administrador reabre projeto concluído, com motivo. A linha de base e o prazo ficam (D2 = A, mais o administrador).
- Quem pode cadastrar duplica qualquer projeto que possa ver. A cópia é um rascunho seu, sem evidências, comentários, histórico, dependências, referências nem lista de acesso.
- O administrador só age em projeto que ele possa ver: no restrito, só a conta root.

## Adendo do dono: correções do relatório de testes (2026-12-29)
Plano: F11, aprovado em 2026-12-29, com D1 a D4 = A (**muda as §§4 a 7** e a decisão de 2026-12-20 sobre root e aprovação).
- O root não decide o pedido que ele mesmo cadastrou. Continua decidindo os dos outros e pode retirar o próprio.
- Enviar para aprovação exige pelo menos uma atividade. O projeto novo é sempre salvo como rascunho; o envio é feito depois, na ficha ou na edição do rascunho.
- Com dado pessoal ou sigiloso, a seção Dados e privacidade precisa de descrição para o envio: "Não se aplica" não é aceito.
- Concluir atividade com dependência pendente exige justificativa própria, que fica no histórico.
- Atividade com prazo depois do prazo final do projeto é aceita, e a saúde passa a "Atenção".
- O aprovador e o substituto são avisados no momento do envio e da troca de aprovador.
- A trilha mostra o resultado real de cada ação do root. A visão geral conta também as ações recusadas.
- Duas etapas ativas do mesmo projeto não têm o mesmo nome.
- Filtro inválido nas listas é avisado, sem listar nada. Formulário com erro mostra no topo a lista dos campos, com link.
- As telas de alertas seguem o idioma de quem lê e informam o idioma do envio. O botão da Microsoft só aparece quando esse login está ligado (**desfeito pela F13**).

## Adendo do dono: correções do segundo relatório de testes (2026-12-29)
Plano: F12, aprovado em 2026-12-29, com D1 e D2 = A.
- Projeto cancelado enquanto era rascunho mantém a visibilidade de rascunho: quem cadastrou, o responsável, o aprovador indicado e o root. Pedido cancelado pelo aprovador continua visível como antes.
- A página da conta root é só de consulta.
- A conta bloqueada por tentativas erradas aparece como bloqueada, com o prazo. Outro administrador pode desbloqueá-la antes, com a senha dele de novo e registro na trilha. Não vale para a própria conta nem para o root.
- Dois aprovadores podem ser substitutos um do outro.

## Adendo do dono: formato da tela de login (2026-12-30)
Plano: F13, aprovado em 2026-12-30, com D1 = A e uma mudança posterior do dono.
- A tela tem sempre o mesmo formato: título acima do cartão, Usuário, Senha, Entrar, "ou" e Entrar com a Microsoft. O campo Usuário recebe o e-mail.
- O botão da Microsoft aparece sempre. Com esse login desligado ou não configurado, o clique volta ao login com um aviso.
- A tela não informa que é ambiente de teste nem que usuário e senha são da conta de emergência. Quem pode entrar com senha não mudou.

## Adendo do dono: prazo por pedido, aceite, trilha da root, dossiê e antivírus (2026-12-30)
Plano: F14, aprovado em 2026-12-30, com D1 a D3 = A (**muda as §§4, 5 e 7**).
- O prazo final de projeto aprovado só muda com pedido aprovado, com motivo de quem pede e de quem decide. Decidem o aprovador, o substituto ou uma pessoa indicada com papel de Aprovador. Um pedido pendente por vez.
- Concluir o projeto exige o aceite da entrega: o responsável envia, o aprovador aceita ou devolve com motivo. Enquanto isso, o projeto fica Aguardando aceite. Projeto reaberto precisa de novo aceite.
- Quem pede não decide, nem a root. Quem cadastrou ou conduz o projeto também não.
- Toda ação da root fica na trilha, aceita ou recusada, inclusive telas abertas, login e endereço inexistente. A trilha tem filtro só da root.
- O projeto pode ser exportado como dossiê em PDF, com o histórico completo, por quem pode vê-lo.
- Todo arquivo de evidência passa pelo ClamAV antes de ser guardado, com o conteúdo do ZIP. Sem verificação limpa, não é guardado nem baixado. ZIP com senha é recusado.
