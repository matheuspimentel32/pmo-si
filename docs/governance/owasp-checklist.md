# Checklist de ameaças: PMO SI

Preencher no G0 (o que se aplica) e conferir no G5. Marque "não se aplica" com uma frase de motivo, nunca em branco.

## OWASP Top 10 para aplicações LLM (2025)

Lista conforme conhecimento do autor do baseline. Confira nomes e descrições na página oficial do OWASP GenAI Security Project antes do G5.

| ID | Risco | Se aplica? | Controle no projeto | Conferido no G5 |
| --- | --- | --- | --- | --- |
| LLM01 | Injeção de prompt | Só na construção | O sistema não chama IA. Na construção: conteúdo da web e de arquivos é tratado como dado, não como instrução; revisão humana de todo diff | [ ] |
| LLM02 | Divulgação de informação sensível | Só na construção | Só dados sintéticos; `.env` e `secrets/` negados ao agente em `.claude/settings.json` | [ ] |
| LLM03 | Cadeia de suprimentos | Sim | Gate 2 para toda biblioteca, mínimo de dependências, lock com hash, confirmar que o pacote existe no registro oficial | [ ] |
| LLM04 | Envenenamento de dados e de modelo | Não se aplica | O sistema não treina nem ajusta modelo | [ ] |
| LLM05 | Tratamento inadequado da saída | Sim | Código gerado pela IA passa por typecheck, testes, lint e revisão manual (G4); SQL sempre parametrizado | [ ] |
| LLM06 | Agência excessiva | Sim | Agente com permissões do projeto: confirmação para instalar pacotes e `git push`; zonas proibidas exigem plano aprovado | [ ] |
| LLM07 | Vazamento do prompt de sistema | Não se aplica | O sistema não tem prompt de sistema; não há IA em tempo de execução | [ ] |
| LLM08 | Fraquezas em vetores e embeddings | Não se aplica | Sem vetores, embeddings ou RAG | [ ] |
| LLM09 | Desinformação | Só na construção | Normas e listas são conferidas na fonte oficial, nunca escritas de memória; suposições marcadas | [ ] |
| LLM10 | Consumo ilimitado | Só na construção | Uma funcionalidade por sessão, contexto limpo; acompanhar uso de tokens | [ ] |

## OWASP Top 10 para aplicações agênticas (2026)

Aplicar quando o assistente ou o próprio sistema executa comandos, edita arquivos ou chama ferramentas. Abra https://genai.owasp.org/resource/owasp-top-10-for-agentic-applications/ e copie a lista para esta tabela no G0.

| ID | Risco | Se aplica? | Controle no projeto | Conferido no G5 |
| --- | --- | --- | --- | --- |
| ASI01 | Agent Goal Hijack | Sim (agente de construção) | Instruções vêm só do dono; texto de páginas, arquivos e subagentes é dado; gates com aprovação humana | [ ] |
| ASI02 | Tool Misuse and Exploitation | Sim | Permissões `deny`/`ask` em `.claude/settings.json`; comandos destrutivos só com aprovação explícita | [ ] |
| ASI03 | Identity and Privilege Abuse | Sim | Agente sem credenciais reais; `git push` com confirmação; nada de produção no WSL | [ ] |
| ASI04 | Agentic Supply Chain Vulnerabilities | Sim | Gate 2 para pacotes; plugins, skills e servidores MCP revisados pelo dono antes de uso | [ ] |
| ASI05 | Unexpected Code Execution (RCE) | Sim | Revisar todo script antes de rodar; agente roda no WSL sem contêiner: **exceção aceita até o G5** (gate-log) | [ ] |
| ASI06 | Memory & Context Poisoning | Sim | `CLAUDE.md` e governança versionados no git; mudanças neles revisadas no diff | [ ] |
| ASI07 | Insecure Inter-Agent Communication | Parcial | Relatórios de subagentes tratados como dado, sem autoridade de aprovação | [ ] |
| ASI08 | Cascading Failures | Baixo | Uma funcionalidade por sessão; testes a cada mudança; regra das três tentativas | [ ] |
| ASI09 | Human-Agent Trust Exploitation | Sim | Aprovação de gate só pelo dono; o agente diz o que verificou e o que não verificou | [ ] |
| ASI10 | Rogue Agents | Baixo | Agentes só iniciados pelo dono; permissões mínimas; histórico das sessões guardado | [ ] |

Fonte: https://genai.owasp.org/top-10-for-agentic-applications-2026/ (nomes copiados da página oficial em 2026-12-20; descrições completas em https://genai.owasp.org/agentic-applications-2026/). O sistema PMO SI em si não tem agente; a lista se aplica ao Claude Code que o constrói.

## Checklist de governança do OWASP (v1.1)

Consulte https://genai.owasp.org/initiatives/llm-applications-cybersecurity-and-governance-checklist/ no G5 e registre aqui o que foi coberto.
