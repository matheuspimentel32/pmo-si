# Baseline de governança de IA para projetos de teste

Versão de 20/12/2026. Fontes consultadas na mesma data (lista no fim).

## 1. Objetivo e escopo

Este baseline reúne as regras de governança de IA que valem para todo projeto de teste (TPRM, privacidade, gestão de acessos e outros), construídos no computador pessoal com apoio de assistentes de IA, para servir de modelo quando algo for levado para a empresa.

Premissas:

- Os projetos são desenvolvidos com assistentes e agentes de IA de código (vibe coding).
- A prioridade é segurança: poucas dependências, banco PostgreSQL, rastreabilidade e revisão humana.
- Os frameworks são referência de boas práticas. O baseline não busca certificação.
- Itens marcados como **proposta** são recomendações deste documento, não exigências de uma fonte.

## 2. Resumo executivo

O roadmap.sh de vibe coding é um bom guia operacional, mas não cobre sozinho a governança. A recomendação é usá-lo como camada diária, sobre quatro referências formais:

- **NIST AI RMF 1.0** como estrutura de governança e ciclo de risco (Govern, Map, Measure, Manage).
- **ISO/IEC 42001:2023** como modelo de política e documentação para a futura adoção na empresa.
- **OWASP Top 10 para LLM (2025) e para Aplicações Agênticas (2026)** como checklist de ameaças técnicas.
- **NIST SP 800-218A (SSDF para IA generativa)** como base de desenvolvimento seguro.

O NIST AI RMF é voluntário e não exige certificação, o que combina com projetos de teste. A ISO/IEC 42001 só entra como referência de estrutura. Já a ISO/IEC 23894 é opcional e só vale se a empresa usar ISO 31000 como método de risco.

O roadmap.sh traz práticas úteis (plano antes do código, uma funcionalidade por sessão, revisão de cada diff, zonas proibidas, plano de migração), mas não trata de logs nas páginas consultadas e aborda gestão de acesso apenas pela revisão de código sensível. Essas lacunas são cobertas pelas camadas de segurança abaixo.

## 3. Frameworks avaliados

Nenhuma referência é obrigatória por lei no Brasil hoje; todas são voluntárias.

| Referência | Natureza | O que cobre | Uso neste baseline |
| --- | --- | --- | --- |
| NIST AI RMF 1.0 | Framework voluntário, neutro quanto a setor | Quatro funções: Govern (transversal), Map, Measure, Manage. Inclui políticas, papéis, treinamento e riscos de terceiros | Esqueleto de governança e ciclo de risco. O NIST informa que a versão 1.0 está em revisão |
| ISO/IEC 42001:2023 | Norma de sistema de gestão de IA, certificável | Cláusulas 4 a 10: contexto, liderança, planejamento, apoio, operação, avaliação e melhoria. Exige avaliação de impacto de IA | Modelo de política e documentação para a empresa. Sem certificação agora |
| ISO/IEC 23894:2023 | Guia de gestão de risco de IA, não certificável | Baseado na ISO 31000. O NIST publica o mapeamento entre este guia e o AI RMF | Opcional, se a empresa já usa ISO 31000 |
| OWASP Top 10 para aplicações LLM (2025) | Lista de riscos técnicos | Injeção de prompt, vazamento de informação sensível, cadeia de suprimentos, envenenamento de dados, agência excessiva, consumo ilimitado, entre outros | Checklist de ameaças por projeto |
| OWASP Top 10 para aplicações agênticas (2026) | Lista de riscos técnicos, publicada em 9/12/2025 | Riscos de agentes autônomos que planejam e executam ações | Quando o assistente puder rodar comandos ou editar arquivos |
| OWASP LLM Cybersecurity and Governance Checklist v1.1 | Checklist para liderança, segurança, privacidade e jurídico | Governança e segurança na adoção de IA generativa | Lista de verificação para o Gate 0 e para a ida à empresa |
| NIST SP 800-218A | Perfil do SSDF (SP 800-218) para IA generativa, de julho de 2024 | Práticas de desenvolvimento seguro para produtores de modelos, produtores de sistemas que usam modelos e adquirentes | Base de desenvolvimento seguro. Usar junto com a SP 800-218 |
| roadmap.sh: Vibe Coding | Guia comunitário, não é norma | Contexto, planejamento, revisão de diff, proteção do código, skills reutilizáveis | Camada operacional do dia a dia |

## 4. Modelo em camadas

Todo projeto herda as camadas 1, 4 e 5 prontas e preenche apenas as fichas das camadas 2 e 3.

| Camada | Pergunta que responde | Referência | Artefato no repositório |
| --- | --- | --- | --- |
| 1. Governança | Quem decide e que risco é aceitável? | NIST AI RMF (Govern), ISO/IEC 42001 | Política de IA, registro de sistemas, matriz de aprovações |
| 2. Risco e impacto do projeto | O que pode dar errado e para quem? | NIST AI RMF (Map, Measure, Manage), avaliação de impacto da ISO/IEC 42001 | Ficha de risco e impacto de uma página por projeto |
| 3. Ameaças técnicas | Como o sistema pode ser atacado ou abusado? | OWASP Top 10 LLM e Agêntico | Checklist de ameaças por projeto |
| 4. Desenvolvimento seguro | Como o código é produzido e verificado? | NIST SP 800-218A e SP 800-218 | Padrões técnicos e pipeline de verificação |
| 5. Operação diária com IA | Como trabalhar com o assistente sem perder o controle? | roadmap.sh Vibe Coding | Arquivo de contexto, skills e fluxo de planejamento |

## 5. Papéis e aprovações

Seis pontos de aprovação (gates) cobrem o ciclo de cada projeto. Como o ambiente é pessoal, os papéis são acumulados pelo dono, mas devem ser exercidos em momentos separados. Na empresa, cada papel passa a ter um responsável distinto.

| Papel | No ambiente pessoal | Na empresa (proposta) |
| --- | --- | --- |
| Dono do sistema | O dono, definindo escopo e aceitando risco | Gestor da área dona do sistema |
| Revisor de segurança | O dono em revisão separada, mais uma sessão de IA com skill de revisão de segurança | Segurança da Informação |
| Revisor de dados e privacidade | O dono, conferindo que só há dados sintéticos | Encarregado de dados (DPO) e Privacidade |
| Aprovador de liberação | O dono, no Gate 5 | Comitê de IA ou instância equivalente |

| Gate | Momento | Critério para passar | Evidência | Origem |
| --- | --- | --- | --- | --- |
| G0. Proposta | Antes de iniciar | Objetivo, classificação dos dados, ferramenta de IA e ficha de risco e impacto preenchidos | Ficha de uma página | Proposta, com base em NIST AI RMF (Map) e ISO/IEC 42001 |
| G1. Plano | Antes de qualquer código de uma funcionalidade | Plano gerado pela IA em modo de planejamento, com arquivos afetados e suposições listadas | Plano salvo no repositório | roadmap.sh |
| G2. Dependência nova | Antes de instalar qualquer biblioteca | Necessidade justificada, alternativa na biblioteca padrão descartada, mantenedor ativo, licença e vulnerabilidades conhecidas verificadas | Registro de dependências | Proposta |
| G3. Mudança de schema | Antes de gerar migração | SQL de ida e de volta, mudanças no código e estratégia de rollback aprovados | Plano de migração | roadmap.sh |
| G4. Merge | Antes de aceitar a mudança | Diff revisado, typecheck, testes e lint passando, revisão de segurança em áreas sensíveis | Commit com resumo da revisão | roadmap.sh e NIST SP 800-218A |
| G5. Liberação ou ida à empresa | Antes de uso real ou apresentação | Avaliação de impacto, checklist OWASP, revisão de privacidade e aprovação formal | Dossiê do projeto | Proposta, com base na ISO/IEC 42001 e no NIST AI RMF |

## 6. Diretrizes de uso de IA

Valem para qualquer sessão com assistente de IA. Cada uma responde a um risco do OWASP ou a uma prática do roadmap.sh.

1. **Dados.** Nunca envie ao assistente dados pessoais reais, segredos, credenciais ou informações da empresa. Use dados sintéticos. Risco: vazamento de informação sensível (OWASP LLM02).
2. **Saída da IA é entrada não confiável.** Valide e sanitize o que o modelo gera. SQL gerado por IA também usa consulta parametrizada.
3. **Humano no controle.** Revise todo diff antes de aceitar. Nunca use aceitação automática de todas as mudanças.
4. **Permissões mínimas para o agente.** Sem acesso a produção, a arquivos .env ou a credenciais. Comandos destrutivos exigem aprovação explícita. Risco: agência excessiva.
5. **Zonas proibidas.** Declare no arquivo de contexto as áreas que a IA não toca sem plano aprovado (autenticação, permissões, migrações, segredos) e repita a restrição no prompt.
6. **Escopo curto.** Cada prompt traz objetivo, restrições, o que não tocar e como verificar.
7. **Rastreabilidade.** Registre no commit a ferramenta e o modelo usados em mudanças relevantes. Proposta.
8. **Proveniência e licenças.** Confira licença e origem do código e das bibliotecas sugeridas pela IA, e confirme que cada pacote sugerido realmente existe antes de instalar.
9. **Custo e consumo.** Acompanhe o uso de tokens e defina limites para evitar consumo ilimitado (OWASP LLM10).
10. **Ferramentas aprovadas.** Só use ferramentas de IA da lista aprovada. Uma ferramenta nova passa por avaliação de terceiros antes do uso. Proposta.
11. **Teste não vira produção.** Nenhum projeto de teste é usado com dados reais sem passar pelo Gate 5.
12. **Eficiência de tokens.** Mantenha o contexto pequeno, escolha modelo e esforço conforme o gate e passe o estado entre sessões por arquivo, não pelo histórico da conversa. Regras práticas na seção 7.2.

## 7. Padrões técnicos

Todos os itens abaixo são **proposta**, com a fonte de apoio indicada quando existe. O roadmap.sh dá exemplos com PostgreSQL, mas não define essa escolha como regra.

| Tema | Padrão | Motivo |
| --- | --- | --- |
| Banco de dados | PostgreSQL como único banco. Usuário da aplicação sem permissão de alterar schema; usuário separado para migrações. Conexão com TLS | Uma tecnologia só reduz a superfície de ataque e facilita a revisão |
| Migrações | Versionadas, com SQL de ida e de volta e plano de rollback aprovado antes de gerar o código | Prática 9 do roadmap.sh |
| Dependências | Preferir a biblioteca padrão da linguagem. Cada biblioteca nova passa pelo Gate 2. Versões fixadas em arquivo de lock, com verificação de hash quando a ferramenta permitir. Auditoria automática de vulnerabilidades a cada mudança | Cadeia de suprimentos é um risco do OWASP LLM Top 10 |
| Segredos | Nunca no repositório. Arquivo .env fora do controle de versão e declarado zona proibida para a IA. Varredura de segredos antes de cada commit | Roadmap.sh, tema de segredos e dados sensíveis |
| Logs e auditoria | Registrar autenticação, mudança de permissão e acesso a dados relevantes, com data, ator e resultado. Nunca registrar segredos nem dados pessoais em texto aberto. Guardar também o histórico das sessões do agente quando a ferramenta permitir | O roadmap.sh não trata de logs nas páginas que consultei. Esta linha é proposta e deve ser mapeada para controles da NIST SP 800-218A e do OWASP |
| Gestão de acesso | Autenticação e autorização ficam em módulos declarados zona proibida. Toda lógica de controle de acesso gerada por IA é revisada manualmente antes do merge | Roadmap.sh pede revisão extra de código de acesso, entrada de usuário e chaves |
| Papéis e SSO (RBAC) | Login centralizado por SSO. Usuários entram em grupos, grupos recebem papéis e papéis carregam as permissões. Nenhuma permissão é dada direto ao usuário | Reduz erro de configuração e facilita revisar e revogar acessos |
| Conta de emergência (break glass) | Pelo menos uma conta administradora local, fora do SSO, para recuperar o sistema se o provedor de identidade falhar ou for mal configurado. Senha longa e única, guardada offline ou em cofre separado. MFA com chave física quando possível. Alerta e log a cada uso, teste periódico e troca da credencial depois de cada uso. No ambiente de teste individual, a conta root local cumpre esse papel. Em produção, a conta de emergência é separada da conta de uso diário | Evita ficar sem acesso administrativo se o SSO cair |
| Qualidade | Typecheck, testes e lint após cada mudança aceita. Se falhar, reverter ou corrigir antes do próximo prompt | Prática 7 do roadmap.sh |
| Ambiente de execução | Rodar agentes em contêiner ou máquina virtual, em conta sem acesso a outros projetos e a credenciais reais | Limita o dano em caso de injeção de prompt ou agência excessiva |
| Local dos projetos | Um projeto por pasta, em `~/projetos/<nome-do-projeto>`, dentro do sistema de arquivos do WSL. Nome em minúsculas, sem acentos, com hífen. Cada pasta tem seu próprio repositório git, `CLAUDE.md` e `docs/governance/`. Não usar `/mnt/c`, `/opt` nem `/var` | A Microsoft recomenda guardar os arquivos no sistema do WSL quando se trabalha com ferramentas Linux, pelo desempenho. `/opt` e `/var` são áreas do sistema (software instalado e dados variáveis), exigem root e não são feitas para desenvolvimento. Uma pasta por projeto impede que registros e regras se misturem |

### 7.1 Padrões de interface

Valem para todo projeto com interface web e são **proposta**, vindos de requisitos do dono do baseline. Se o projeto for só API ou linha de comando, registre "não se aplica" na ficha de risco e impacto.

**1. Idioma: português (Brasil) e inglês (EUA)**

- Botão fixo no canto superior direito de todas as telas, inclusive a de login, com duas opções: Português (Brasil), com a bandeira do Brasil, e English (US), com a bandeira dos Estados Unidos. A opção ativa fica destacada.
- As bandeiras são desenhos SVG próprios, guardados no projeto. Emoji de bandeira não serve: em muitos computadores Windows ele aparece como duas letras.
- Todo texto visível vem de dois dicionários (pt-BR e en-US). Nenhum texto fixo no código das telas. Isso inclui mensagens de erro, e-mails e relatórios.
- O idioma inicial é o do navegador. A escolha fica lembrada como preferência de interface, sem dados pessoais. O atributo `lang` do HTML acompanha a escolha.
- Datas, números e moedas seguem o idioma escolhido, usando o recurso nativo do navegador (`Intl`), sem biblioteca.
- A tradução entra na tela como texto, nunca como HTML, para não abrir brecha de XSS.
- O botão funciona por teclado, tem nome acessível e alvo de toque de pelo menos 44 x 44 px.
- Sem biblioteca de internacionalização por padrão. Se for preciso, passa pelo Gate 2.

**2. Favicon**

- Todo projeto tem favicon próprio: desenho original ligado ao tema do sistema, feito pela IA em SVG (`favicon.svg`).
- Forma simples e uma ou duas cores, legível em 16 x 16 px e com contraste em fundo claro e escuro.
- Declarado no `<head>`. Quando houver ferramenta para isso sem acrescentar dependência ao projeto, gerar também `favicon.ico` e `apple-touch-icon` em PNG de 180 x 180 px.
- Sem logotipos ou marcas de terceiros nem da empresa.

**3. Layout responsivo**

- Mesmo conteúdo e mesmas funções em todos os tamanhos, sem versão separada. Começar pelo celular e ampliar.
- CSS fluido: grid e flex, `rem`, `clamp()`, `minmax()` e porcentagens, `<meta name="viewport" content="width=device-width, initial-scale=1">`, nenhuma largura fixa em pixels para contêineres e nenhuma rolagem horizontal. Tabelas largas rolam dentro do próprio quadro ou viram cartões.
- Preferir CSS próprio a um framework. Se usar framework, passa pelo Gate 2.
- Nada que dependa só de passar o mouse. Foco visível e navegação por teclado, que também serve de base para controle remoto de TV. Alvos de toque de pelo menos 44 x 44 px.
- Em telas grandes (a partir de 1920 px de largura), aumentar a fonte base e o espaçamento de forma proporcional para leitura à distância, com contraste alto. O aumento exato é proposta e deve ser ajustado depois de ver o sistema numa TV real.

Tamanhos de verificação (largura x altura em pixels CSS, proposta):

| Dispositivo | Tamanho |
| --- | --- |
| Celular na vertical | 390 x 844 |
| Celular na horizontal | 844 x 390 |
| Tablet na vertical | 768 x 1024 |
| Tablet na horizontal | 1024 x 768 |
| Notebook | 1366 x 768 |
| Desktop | 1920 x 1080 |
| Monitor grande | 2560 x 1440 |
| TV, vista de longe | 1920 x 1080, com o ajuste de tela grande |

A verificação do Gate 4 é uma captura de tela em cada tamanho, feita pelo modo de dispositivo do navegador, sem dependência. Automatizar com uma ferramenta de teste de navegador só como dependência de desenvolvimento aprovada no Gate 2.

### 7.2 Eficiência de tokens

Aplica a diretriz 12. Contexto menor custa menos e melhora a qualidade das respostas.

**Contexto da sessão**
- `/clear` ao trocar de assunto.
- `/compact` com instrução do que preservar (decisões de gate, arquivos alterados, testes, próximo passo).
- Esc e `/rewind` assim que o rumo estiver errado, em vez de corrigir por cima.
- `/usage` e `/context` para medir o consumo.
- Depois de horas parado, `/clear` e retomar pelo gate-log.

**Modelo e esforço**
- Modelo mais forte em G0, G1, G3 e revisão de segurança. Sonnet para executar plano aprovado.
- Troca de modelo só ao abrir a sessão ou ao aprovar o plano, porque a troca perde o cache.
- `/effort` mais baixo em tarefa simples.

**Arquivos e leitura**
- `CLAUDE.md` com menos de 50 linhas.
- Sessão nova lê só o `CLAUDE.md`, o gate-log e o plano da funcionalidade.
- Nunca colar log inteiro: filtrar com `grep` ou `tail`, ou usar subagente.
- Bloquear a leitura de pastas pesadas (`node_modules`, `dist`, `build`, `.venv`, `*.log`) em `.claude/settings.json`.

**Prompts e ferramentas**
- Prompt específico, com critério de verificação.
- MCP só se necessário; preferir CLI.
- Plugin de inteligência de código só com Gate 2.
- Sem `/loop` nem tarefa agendada ociosa.

**Passagem de bastão**
- No fim de cada funcionalidade, gravar no gate-log o estado, as decisões e o próximo passo, para a sessão seguinte começar do arquivo, não do histórico.

## 8. Fluxo de trabalho com IA

As dez práticas do guia de melhores práticas do roadmap.sh e como entram no baseline.

| # | Prática do roadmap.sh | Regra adotada | Gate |
| --- | --- | --- | --- |
| 1 | Arquivo de contexto enxuto e atual | Manter o arquivo com menos de 50 linhas quando possível, sem notas temporárias | Todos |
| 2 | Reiniciar o contexto entre funcionalidades | Uma funcionalidade por sessão. Ao terminar, limpar o contexto e reenviar só objetivo, estado e restrições | G1 |
| 3 | Planejar antes de cada funcionalidade | Pedir plano com arquivos afetados e lista de suposições antes de qualquer código | G1 |
| 4 | Prompts com escopo e restrições | Objetivo, restrições, o que não tocar e como verificar | G1 |
| 5 | Dar um arquivo de exemplo | Apontar um arquivo modelo do projeto em vez de descrever estilo | G1 |
| 6 | Revisar todo diff | Checar exclusões, mudanças de API pública, dependências novas, chaves no código, arquivos proibidos e schema | G4 |
| 7 | Rodar testes após cada mudança | Typecheck, testes e lint a cada mudança aceita | G4 |
| 8 | Declarar zonas proibidas | Listar no arquivo de contexto e repetir no prompt | G1 |
| 9 | Plano de migração antes de mudar schema | SQL de ida e volta, ajustes de código e rollback | G3 |
| 10 | Skills para tarefas repetitivas | Criar skills de testes, revisão de segurança, refatoração segura e migração segura, depois de repetir o padrão três ou quatro vezes | G4 |

O roadmap.sh também lista, em outros nós, temas como segredos e dados sensíveis, licenciamento e proveniência de código, dívida técnica, dependência excessiva da IA e consciência de custo e tokens. Eles estão cobertos nas diretrizes e nos padrões técnicos acima.

**Regra local (proposta):** se a IA não resolver o problema em três tentativas, pare, resuma o estado e recomece em sessão nova. A regra dos três chats não aparece nas páginas do roadmap.sh que foram consultadas. A prática equivalente ali é reiniciar o contexto a cada funcionalidade e voltar a um ponto anterior quando o rumo erra.

## 9. Checklists por fase

**Antes de começar (G0 e G1)**

- [ ] Ficha de risco e impacto de uma página preenchida
- [ ] Dados classificados e confirmados como sintéticos
- [ ] Arquivo de contexto criado, com zonas proibidas
- [ ] Plano da funcionalidade gerado e revisado, com suposições listadas
- [ ] Projeto em sua própria pasta em `~/projetos/<nome>`, com git e `docs/governance/`
- [ ] Definido se há interface web (se houver, valem os padrões da seção 7.1)

**Durante o desenvolvimento (G2 e G3)**

- [ ] Uma funcionalidade por sessão, com contexto limpo entre elas
- [ ] Cada dependência nova justificada e registrada
- [ ] Plano de migração aprovado antes de qualquer mudança de schema
- [ ] Nenhum segredo no código, nos prompts ou nos logs
- [ ] Ao terminar cada funcionalidade, estado, decisões e próximo passo gravados no gate-log (passagem de bastão)

**Antes de aceitar uma mudança (G4)**

- [ ] Diff lido: exclusões, API pública, dependências, chaves, arquivos proibidos, schema
- [ ] Typecheck, testes e lint passando
- [ ] Lógica de acesso, entrada de usuário e SQL revisados manualmente
- [ ] Commit registra o resumo da revisão e a ferramenta de IA usada
- [ ] Se há interface web: botão de idioma PT-BR e EN-US com bandeiras no canto superior direito, nenhum texto fora dos dicionários, favicon presente e layout conferido nos tamanhos da seção 7.1

**Antes de levar à empresa (G5)**

- [ ] Avaliação de impacto concluída
- [ ] Checklist do OWASP Top 10 LLM e, se houver agente, do Top 10 agêntico
- [ ] Revisão de privacidade e de requisitos setoriais aplicáveis
- [ ] Dependências auditadas e licenças conferidas
- [ ] Aprovação formal registrada
- [ ] Conta de emergência separada da conta de uso diário, com cofre, MFA, alerta e teste periódico
- [ ] Acesso por SSO com papéis e grupos, sem permissão direta a usuários

## 10. Contexto regulatório no Brasil

O PL 2.338/2023, que cria o marco legal da IA, está na fase final de tramitação. Em 16/12/2026 a Câmara dos Deputados aprovou o regime de urgência, o que permite votar direto em Plenário, e o governo trabalha para aprovar o texto ainda em 2026. Há um substitutivo da Câmara com versão de 16/12/2026, que diverge do texto aprovado pelo Senado.

Segundo a cobertura da imprensa, o projeto trata de transparência, avaliação de riscos e responsabilidade por decisões automatizadas. Esses temas já estão contemplados nas fichas de risco e impacto e nos gates deste baseline. O texto final pode mudar, então a revisão deste baseline deve ser refeita quando a lei for sancionada.

A LGPD continua valendo para qualquer sistema que trate dados pessoais, o que reforça a regra de usar apenas dados sintéticos nos projetos de teste.

## 11. Lacunas em aberto

Itens levantados na conversa de construção deste baseline que ainda não viraram regra. Cada projeto deve decidir sobre eles no Gate 0 e registrar a decisão.

- **Backup e restauração.** Banco PostgreSQL sem backup testado é risco. Se adotada, a regra deve exigir teste de restauração, não só a cópia.
- **Gestão de vulnerabilidades em dependências.** Varredura periódica e versões travadas para as bibliotecas que restarem. Parte disso já está na linha de dependências, mas sem periodicidade definida.
- **Ciclo de vida dos dados.** Retenção, descarte e criptografia em repouso e em trânsito. Pesa mais nos projetos de privacidade.
- **Monitoramento e resposta a incidentes.** Mais relevante na fase de produção.

## 12. Template do arquivo de contexto

Fica em `assets/CLAUDE.md.template` da skill. O arquivo, nomeado conforme a ferramenta (CLAUDE.md, AGENTS.md ou equivalente), deve ter menos de 50 linhas.

## 13. Fontes

- roadmap.sh: Vibe Coding best practices, https://roadmap.sh/vibe-coding/best-practices (lido na íntegra)
- roadmap.sh: Vibe Coding, https://roadmap.sh/vibe-coding
- NIST AI RMF Core, https://airc.nist.gov/airmf-resources/airmf/5-sec-core/
- NIST AI RMF 1.0, https://nvlpubs.nist.gov/nistpubs/ai/NIST.AI.100-1.pdf
- ISO, ISO/IEC 42001 explicada, https://www.iso.org/en/home/insights-news/resources/iso-42001-explained-what-it-is.html
- ISO, página da norma ISO/IEC 42001, https://www.iso.org/standard/81230.html
- Cloud Security Alliance, requisitos da ISO 42001, https://cloudsecurityalliance.org/blog/2024/11/25/what-are-the-iso-42001-requirements
- NIST, mapeamento ISO/IEC 23894 e AI RMF, https://airc.nist.gov/documents/3/ai-2025-00109_revised_ISO_IEC_23894_Crosswalk_to_the_NIST_AI_RMF.pdf
- OWASP, LLM Applications Cybersecurity and Governance Checklist, https://genai.owasp.org/initiatives/llm-applications-cybersecurity-and-governance-checklist/
- OWASP, Top 10 for Agentic Applications 2026, https://genai.owasp.org/resource/owasp-top-10-for-agentic-applications/
- DEV Community, OWASP LLM Top 10 para engenheiros, https://dev.to/amasen/owasp-llm-top-10-what-every-engineer-building-with-ai-needs-to-know-in-2025-2gp8
- NIST SP 800-218A, https://csrc.nist.gov/pubs/sp/800/218/a/final
- Times Brasil, urgência do PL 2.338/2023, https://timesbrasil.com.br/brasil/camara-aprova-urgencia-para-projeto-que-regulamenta-a-inteligencia-artificial-no-brasil/
- Machado Meyer, urgência do PL de IA, https://www.machadomeyer.com.br/inteligencia-juridica/direito-digital-e-protecao-de-dados/camara-aprova-urgencia-para-o-pl-de-ia-e-relator-propoe-lei-geral
- Exame, marco legal da IA, https://exame.com/inteligencia-artificial/marco-legal-da-inteligencia-artificial-pl-2338-o-que-muda-para-empresas-com-a-nova-lei/
- Comparativo Senado x Câmara do PL 2.338, https://cesconbarrieu.com.br/comparativo-novo-texto-do-pl-2338/
- Microsoft, ambiente de desenvolvimento no WSL (onde guardar os arquivos), https://learn.microsoft.com/en-us/windows/wsl/setup/environment

Só o guia de melhores práticas do roadmap.sh foi lido na íntegra; as demais fontes foram consultadas por trechos de busca. Abra as normas originais antes de citá-las na empresa.
