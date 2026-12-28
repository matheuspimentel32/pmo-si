# F8: retorno do dono depois do teste (2026-12-27)

G1 e G3 aprovados **antecipadamente** pelo dono em 2026-12-27, antes de ler este plano e o SQL, com as seis entregas na mesma sessão. **G4 aprovado pelo dono em 2026-12-28.**

## Decisões do dono
1. Cada projeto é **aberto** a todos ou **restrito**. Quem cadastra define; o aprovador confere e pode mudar. Depois da aprovação, mudam o responsável e o aprovador (ou o substituto).
2. Dá para adicionar pessoas e grupos inteiros, cada um com um nível: **acompanhar** ou **acompanhar e comentar**.
3. O ticket do Jira vira **Referência**, texto livre. Sai a configuração do Jira.
4. A trilha de auditoria grava o **IP de origem**. O IP pode ser dado pessoal: exceção à regra "nunca dados pessoais nos logs", aceita pelo dono por ser essencial à segurança.
5. Só a root troca senha no sistema. As demais pessoas usam a senha da Microsoft.
6. O menu de Administração tem opções próprias, por assunto.

## Entregas
| # | O quê | Zona proibida | Migração |
| --- | --- | --- | --- |
| 8.1 | Administração: submenu por assunto, visão geral com indicadores, uma tela por assunto | — | — |
| 8.2 | Trilha de auditoria conforme o OWASP Logging Cheat Sheet | logs de segurança | 0019 |
| 8.3 | Acesso por projeto | autorização | 0020 |
| 8.4 | Início: "Meus projetos", com gráfico ao expandir | — | — |
| 8.5 | Textos formais e campo Referência | — | 0021 |
| 8.6 | Root troca a senha quando quiser | autenticação | — |

## Regra de acesso (8.3)
- Rascunho: como na F7.5 (quem cadastrou, responsável, aprovador, root).
- Aberto: quem tem `project.view`.
- Restrito: quem cadastrou, responsável, aprovador e substituto, quem tem atividade, root. As pessoas e os grupos adicionados só valem **depois da aprovação**, porque o aprovador precisa concordar.
- Projeto fora do alcance responde 404, igual a projeto inexistente, com evento `access.denied`.
- Comentar: participantes seguem o papel, como na F7.2. Para quem foi adicionado vale o nível; o nível da pessoa vence o do grupo; entre grupos, vale o maior.
- A lista não dá papel nem permissão: sem `project.view` pela cadeia grupo → papel, nada abre. A regra "nada direto ao usuário" continua valendo para permissões.
- Mudança de acesso vira evento de segurança e linha no histórico, só com ids.

## Suposições
- S1. Projetos que já existem continuam abertos.
- S2. Administrador não vê projeto restrito só por ser administrador.
- S3. Modo TV mostra só projetos abertos, porque a tela fica exposta na sala. O canal do Teams também.
- S4. Dependência de um projeto que a pessoa não vê aparece sem o título.
- S5. Início: "Meus projetos" substitui "Projetos em risco ou parados"; os que pedem atenção vêm primeiro. A root vê todos.
- S6. O IP vem da conexão. Atrás de proxy, só se usa `X-Forwarded-For` quando o proxy está em `PMO_TRUSTED_PROXIES`.
- S7. O log do processo continua sem IP; só a trilha no banco e a fila do SIEM levam.
- S8. A trilha não tem prazo de retenção: a F4.2 retirou a limpeza por prazo, e ninguém apaga eventos.

## Volta
SQL de volta em cada migração, testado em PostgreSQL temporário. A volta da 0019 perde origem e requisição dos eventos; a da 0020 perde as listas de acesso e **reabre os projetos restritos**; a da 0021 perde referências fora do formato do Jira e o endereço do Jira. Faça `pg_dump` antes.
