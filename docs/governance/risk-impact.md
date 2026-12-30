# Ficha de risco e impacto: PMO SI

Data: 2026-12-20 · Dono: Matheus (dono do projeto) · Gate: G0 · Estado: **aprovado em 2026-12-20**

Uma página. Baseada nas funções Map, Measure e Manage do NIST AI RMF e na avaliação de impacto da ISO/IEC 42001. Itens marcados **suposição** não vieram de `docs/spec.md`.

## 1. Finalidade
- O que o sistema faz e para quem: sistema web para a equipe de Segurança da Informação registrar, aprovar e acompanhar projetos, etapas, atividades e dependências, com saúde automática, histórico imutável e alertas simulados (spec §1).
- Fora do escopo: horas e custos, Gantt completo, integração bidirecional com Jira, aprovação em vários níveis, projetos restritos, mensagens individuais no Teams (spec §11). Envio real de e-mail e Teams só no G5 (spec §8).

## 2. Dados
- Tipos de dados tratados: nomes e e-mails de pessoas fictícias, grupos e papéis, projetos, etapas, atividades, prazos, motivos, histórico de mudanças, chaves de tickets do Jira (texto), retratos diários e fila de alertas (outbox). Classificação: **interno** quando houver dados reais; hoje **sintético, sem sensibilidade** (**suposição** sobre a classificação).
- Confirmado que são só dados sintéticos? **Sim** (spec §2). Seed com cerca de 6 usuários, 3 grupos e 8 projetos, com domínio de e-mail reservado `example.com` (**suposição**: o domínio).
- Plano antes do Gate 5: reclassificar com dados reais (nomes e e-mails corporativos são dados pessoais pela LGPD) e passar por revisão de privacidade.

## 3. Uso de IA
- Ferramenta e modelo usados para construir: Claude Code, modelo Claude Opus 5.5 (`claude-opus-5-5`).
- O sistema chama IA em tempo de execução? **Não** (nada na spec pede isso). OWASP LLM Top 10 se aplica só ao processo de construção.
- O agente executa comandos ou edita arquivos? **Sim**: o Claude Code edita arquivos e roda comandos no WSL. Aplicar o OWASP Top 10 Agêntico (ver `owasp-checklist.md`).

## 3.2 Stack
- Go + PostgreSQL, renderização no servidor, CSS próprio, JavaScript puro mínimo, gráficos em SVG. Dependência prevista: `pgx` (driver); ferramenta de desenvolvimento: `govulncheck`. Ambas passam pelo G2. Escolha delegada pelo dono ao assistente em 2026-12-20.

## 3.1 Interface
- O sistema tem interface web? **Sim** (spec §1, §10). Valem idioma PT-BR e EN-US, favicon e layout responsivo (baseline 7.1), incluindo o modo TV.

## 4. Quem é afetado
- Papéis (spec §9): Membro, Responsável pelo projeto, Aprovador, Leitor, Administrador. Grupos do seed (**suposição**): *Gestão SI* → Aprovador + Responsável; *Equipe SI* → Membro + Responsável; *Observadores* → Leitor; mais *Administração* → Administrador (4º grupo, a spec fala em "cerca de 3"). Break glass: conta local `root`, fora do SSO.
- Quem pode ser prejudicado por erro ou abuso: solicitantes (aprovação indevida ou perdida), responsáveis e membros (atribuição ou saúde errada expõe a pessoa em reunião, inclusive no modo TV), gestão (decisão com base em painel errado).

## 5. Riscos principais
| Risco | Origem | Prob. | Impacto | Controle previsto |
| --- | --- | --- | --- | --- |
| Quem solicita aprova o próprio projeto | Operação / acesso | Média | Alto | Separação de funções no servidor: aprovador ≠ quem cadastrou e ≠ responsável indicado (dono, 2026-12-20); teste automatizado; recusa registrada no histórico |
| Escalada de privilégio (admin aprova, membro cria atividade alheia) | Acesso | Média | Alto | Checagem de permissão no servidor em toda operação; admin sem papel de aprovador; testes por papel |
| Histórico adulterado ou apagado | Integridade | Baixa | Alto | Tabela só de inserção; usuário da aplicação sem UPDATE/DELETE nela; trigger que recusa alteração |
| XSS por texto livre (título, motivo, nomes) | OWASP web | Média | Médio | Escape automático na renderização, tradução como texto, CSP restritiva |
| CSRF em ações de aprovação | OWASP web | Média | Alto | Token CSRF por sessão, cookie `SameSite=Strict`, `HttpOnly` |
| Login simulado ir para produção | Operação | Baixa | Alto | Login simulado atrás de uma interface, desligado por configuração fora do ambiente de teste e bloqueado no G5 |
| Dependência circular ou travamento silencioso | Operação | Média | Médio | Validação de ciclo no servidor; alerta de aprovação parada sem substituto |
| Painel/TV expõe informação a quem passa | Privacidade | Média | Baixo (sintético) | Reavaliar no G5; modo TV mostra só portfólio, sem motivos detalhados (**suposição**) |
| Pacote inventado ou malicioso sugerido pela IA | OWASP LLM03 / ASI04 | Média | Alto | Gate 2, mínimo de dependências, lock com hash |
| Agente com acesso amplo no WSL (outros projetos, `/mnt/c`) | ASI02 / ASI05 | Média | Médio | Permissões do projeto, revisão humana; o baseline pede contêiner ou VM: **exceção aceita até o G5** (gate-log) |
| Segredo no repositório | Operação | Baixa | Alto | `.env` fora do git e negado ao agente; varredura de segredos antes do commit |

## 5.1 Usuários locais (F9, 2026-12-27)
**Exceção ao baseline 7** (login centralizado por SSO), pedida pelo dono para empresa sem SSO: com o login da Microsoft desligado, entram usuários locais com senha e MFA obrigatório. Ligado, eles não entram.

| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Desligar o SSO reabre a entrada de local que já saiu da empresa | Média | Alto | MFA, aviso na tela com a quantidade, evento na trilha; desativar no PMO SI quem sai |
| Página falsa pede senha e código na hora | Média | Alto | Código vale uma vez e por pouco tempo; WebAuthn a avaliar no G5 |
| Erro no código próprio de TOTP, QR code ou sessão pendente | Baixa | Alto | Vetores da RFC 6238, leitor de QR independente, teste em todas as rotas; revisão por outra pessoa no G5 |
| Administrador usa a senha provisória antes da pessoa | Baixa | Alto | Validade de 3 dias, troca obrigatória, evento com o autor; a pessoa percebe, porque a senha dela não funciona |
| Perda do arquivo `mfa-key` | Baixa | Médio | Aviso no log; redefinir o acesso de cada um |

## 5.2 Corrigir, trocar aprovador, reabrir e duplicar (F10, 2026-12-28)
| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Trocar o aprovador para escolher alguém mais favorável | Média | Alto | Quem cadastrou e o responsável não trocam, nem sendo administradores; motivo, senha de novo, histórico e trilha; aviso ao novo aprovador |
| Administrador com autoatribuição ligada e papel Aprovador se indica como aprovador | Baixa | Alto | Autoatribuição desligada por padrão; a visão geral da Administração lista contas com os dois papéis |
| Reabrir retoma projeto sem nova aprovação | Média | Médio | Motivo obrigatório; responsável e aprovador avisados; o aprovador pode cancelar |
| Cópia de projeto restrito vira aberta | Baixa | Médio | Nasce restrita; o aprovador confere o acesso; a trilha liga a cópia à origem |

## 5.3 Correções do relatório de testes (F11, 2026-12-29)
| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Root cadastra e aprova o próprio projeto | Baixa | Alto | Recusado no servidor desde a F11; antes era exceção aceita. O root ainda aprova pedidos de outras pessoas, com registro crítico |
| Instalação só com o root: o pedido dele fica sem quem decida | Baixa | Médio | Cadastrar um aprovador ativo; a varredura avisa que não há aprovador disponível |
| Evento do root gravado depois da ação: se a gravação falhar, a ação já ocorreu | Baixa | Médio | A mudança em projeto tem histórico próprio, na mesma transação, com a marca do root; a falha vai para o log do servidor |
| Dependência pendente ignorada ao concluir a atividade | Média | Médio | Justificativa própria obrigatória, no histórico e na exportação; o texto é livre e cabe ao responsável do projeto conferir |
| Descrição genérica na seção de dados só para passar no envio | Média | Médio | O aprovador lê a seção antes de decidir e pode devolver para correção |

## 5.4 Correções do segundo relatório de testes (F12, 2026-12-29)
| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Rascunho cancelado exposto a quem não via o rascunho | Baixa | Médio | Regra única de acesso (`access.go`), reconhecida pelo histórico, que o banco não deixa apagar; teste com cada perfil em cada tela |
| Administrador desbloqueia conta sob ataque de senha | Média | Médio | Senha do administrador de novo, evento na trilha, aviso na tela para confirmar com a pessoa e novo bloqueio depois de cinco erros |
| Administrador desbloqueia a própria conta para continuar tentando | Baixa | Médio | Recusado no servidor, com registro; a conta root também só espera o prazo |
| Dois aprovadores substitutos um do outro aprovam pedidos em troca de favor | Baixa | Médio | Ninguém decide pedido que cadastrou ou conduz; cada decisão tem motivo, histórico e marca de substituto |

## 5.5 Pedido de prazo, aceite, trilha da root, dossiê e antivírus (F14, 2026-12-30)
**Exceção à regra de registro** (só números na trilha, nunca nomes): o **nome do arquivo** recusado ou bloqueado pelo antivírus vai para a trilha, a pedido do dono. O nome pode ter dado pessoal e a trilha não se apaga. Reavaliar no G5 com a pessoa responsável pela privacidade.

| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Quem pede decide o próprio prazo ou aceite | Média | Alto | Uma regra só no servidor, repetida no banco, com a root incluída; recusa na trilha |
| Aprovador ausente e sem substituto trava o pedido ou o aceite | Média | Médio | Retirar e pedir de novo, indicando outra pessoa; trocar o aprovador antes do envio |
| A root envia a entrega para aceite e depois não está disponível: só ela retira o envio | Baixa | Baixo | O aprovador pode devolver a entrega |
| Arquivo malicioso guardado como evidência | Média | Alto | ClamAV antes de guardar; o banco recusa arquivo novo sem resultado limpo; download só de arquivo limpo |
| Ameaça que o ClamAV não conhece passa como limpa | Média | Alto | Arquivo sempre baixado, nunca aberto na página; definições atualizadas pelo freshclam e aviso após 7 dias. O arquivo não é verificado de novo depois |
| PDF com senha esconde o conteúdo do antivírus | Média | Médio | Aceito (S10); reavaliar no G5 |
| ClamAV fora do ar impede anexar arquivo | Média | Baixo | Recusa com aviso, tela Administração > Antivírus e conclusão por comentário |
| ZIP feito para esgotar memória ou disco | Média | Médio | Limites de arquivos, níveis e tamanho aberto de verdade; 30 s; duas verificações por vez |
| Dossiê em PDF circula fora do sistema | Média | Médio | Só para quem vê o projeto; cada geração fica na trilha; rodapé com quem gerou e quando |

## 5.6 Envio de e-mail (F15, 2026-12-30)
| Risco | Prob. | Impacto | Controle |
| --- | --- | --- | --- |
| Segredo vazado permite enviar por qualquer caixa da empresa (`Mail.Send`) | Baixa | Alto | Arquivo `600` fora do banco, do backup, do log e das telas; aplicativo próprio; limitar a uma caixa no Exchange (`docs/setup/email.md`), por conta de cada empresa |
| Título de projeto sai do sistema por e-mail | Média | Médio | Só para quem pode ver o projeto na hora do envio; nunca no assunto; cada pessoa escolhe os seus alertas |
| Administrador troca o remetente ou o aplicativo para desviar mensagens | Baixa | Médio | Senha de novo, evento na trilha e desligamento até novo teste, garantido pelo banco |
| Segredo vencido para o envio sem ninguém notar | Média | Médio | Aviso 30 dias antes; motivo da falha em Alertas gerados; os alertas continuam na tela |
| E-mail repetido se o servidor cair no meio do envio | Baixa | Baixo | Aceito (S8): melhor repetir do que perder |

## 6. Decisões sobre as lacunas em aberto
| Tema | Decisão | Motivo |
| --- | --- | --- |
| Backup e restauração | Não montar no ambiente local. Backup será configurado na AWS (decisão do dono, 2026-12-20). **Suposição:** teste de restauração na AWS entra no checklist do G5 | Dados locais são sintéticos e recriáveis pelo seed |
| Gestão de vulnerabilidades | Verificador oficial da linguagem (`govulncheck` ou `pip-audit`) a cada G4 e antes do G5; versões travadas no lock. Ferramenta de desenvolvimento passa pelo G2 (decisão do dono, 2026-12-20) | Cadeia de suprimentos (OWASP LLM03 / ASI04) com custo baixo |
| Ciclo de vida dos dados | **Desde 2026-12-22 (decisão do dono, plano F4.2):** sem retenção por prazo; excluir o usuário apaga nome, e-mail e login na hora, e os logs ficam só com o número. *Texto anterior, substituído:* Retenção e descarte configuráveis na Administração, a partir de 1 dia, com MFA (adendo do dono, 2026-12-20). Descarte = **anonimização** (nomes, e-mails e textos livres substituídos; evento mantido), registrada no log como "anonimizado automaticamente pelo sistema", com data, item e regra aplicada (decisão do dono, 2026-12-20). Ações críticas pedem reautenticação: no teste, a senha do usuário de novo (decisão do dono, 2026-12-20); MFA real via provedor de identidade no G5. **Suposição** da lista de ações críticas: retenção, descarte, usuários/grupos/papéis, parâmetros, SIEM, uso do root. **Suposição:** TLS na conexão agora; criptografia em repouso no G5/AWS | Requisito do dono |
| Monitoramento e incidentes | Opção B: logs estruturados + tela de eventos de segurança na Administração (logins falhos, uso do root, mudança de papel, falha de reautenticação, anonimização). Integração com SIEM configurável, com escolha de quais categorias de log são enviadas; no teste, envio simulado (fila visível, nada sai). Sessão expira após 30 min (decisões do dono, 2026-12-20). **Suposição:** formatos JSON via HTTPS e syslog RFC 5424; endpoint e credencial só no G5, fora do repositório; timeout por inatividade. Modo TV fica fora do timeout (dono, 2026-12-20); **suposição:** a sessão em modo TV só mostra o painel em leitura, e sair do modo TV pede a senha de novo | Requisitos do dono |

## 7. Risco residual e aprovação
- Risco residual aceito: riscos da seção 5 com os controles previstos, a exceção do WSL (gate-log) e as suposições desta ficha
- Aprovado por (G0): Matheus (dono) em 2026-12-20
