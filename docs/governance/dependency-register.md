# Registro de dependências: PMO SI

Cada linha é uma aprovação do Gate 2. Nenhuma biblioteca é instalada antes de ter linha aqui.

| Data | Pacote e versão | Para que serve | Biblioteca padrão descartada porque | Mantenedor e última versão | Licença | Vulnerabilidades conhecidas conferidas | Pacote existe no registro oficial (sim/não) | Aprovado por |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 2026-12-20 | `github.com/jackc/pgx/v5` **v5.13.0** (11/11/2026) | Driver PostgreSQL e pool de conexões, com TLS (funcionalidade 1.1) | A biblioteca padrão (`database/sql`) não traz driver do PostgreSQL. Escrever o protocolo à mão seria mais código sensível e mais risco | Jack Christensen (jackc). Repositório ativo (último push em 13/12/2026), não arquivado, cerca de 14,5 mil estrelas. É o driver Go mais usado para PostgreSQL | MIT | OSV/Go vuln DB em 20/12/2026: **nenhuma na v5.13.0**. Histórico corrigido: GO-2024-2567, GO-2024-2606 (injeção de SQL, CVE-2024-27304), GO-2026-4771 e GO-2026-4772 (memória, corrigidas na 5.9.0), GO-2026-5004 (injeção de SQL só no protocolo simples, corrigida na 5.9.2) | Sim (proxy.golang.org; hash conferido pelo sum.golang.org) | Matheus (dono), 2026-12-20 |
| 2026-12-20 | ↳ transitivas do pgx (entram no binário): `jackc/pgpassfile` v1.0.0, `jackc/pgservicefile` v0.0.0-20240606, `jackc/puddle/v2` v2.2.3, `golang.org/x/text` v0.41.0, `golang.org/x/sync` v0.22.0 | Leitura de arquivo de senha/serviço do libpq, pool de conexões, codificação de texto | Vêm junto com o pgx | jackc: mesmo mantenedor. `golang.org/x/*`: equipe do Go | MIT (jackc) e BSD-3-Clause (Go) | OSV em 20/12/2026: nenhuma nas versões listadas | Sim | Matheus (dono), 2026-12-20 (com o pgx) |
| 2026-12-20 | ↳ transitivas só de teste do pgx (aparecem no go.sum, **não** entram no binário): `stretchr/testify`, `davecgh/go-spew`, `pmezard/go-difflib`, `kr/pretty`, `gopkg.in/check.v1`, `gopkg.in/yaml.v3` | Testes internos do pgx | — | — | MIT, ISC, BSD | Conferir no `govulncheck` (só avisa se o código usado for afetado) | Sim | Matheus (dono), 2026-12-20 (com o pgx) |
| 2026-12-20 | `golang.org/x/vuln/cmd/govulncheck` **v1.11.0** (10/12/2026) — ferramenta de desenvolvimento | Procura vulnerabilidades conhecidas no código e nas dependências, a cada G4 e antes do G5 (decisão do G0) | A biblioteca padrão não tem auditoria de vulnerabilidades | Equipe do Go (golang.org/x) | BSD-3-Clause | OSV em 20/12/2026: nenhuma na v1.11.0 | Sim | Matheus (dono), 2026-12-20 |
| 2026-12-22 | `github.com/coreos/go-oidc/v3` **v3.22.0** (03/12/2026) | Login pelo Entra ID: busca as chaves do provedor e valida o ID token (funcionalidade 5.1). Instalado em 2026-12-22 | A biblioteca padrão não valida token OIDC. Escrever à mão seria código próprio na parte mais sensível | coreos. Último push em 03/12/2026, não arquivado, cerca de 2,5 mil estrelas | Apache-2.0 | OSV em 22/12/2026: nenhuma na v3.22.0 | Sim (proxy.golang.org) | Matheus (dono), 2026-12-22 |
| 2026-12-22 | ↳ vêm com o go-oidc: `golang.org/x/oauth2` **v0.38.0** e `github.com/go-jose/go-jose/v4` **v4.1.9** | Troca do código por token e leitura do JWT | Vêm junto com o go-oidc | Equipe do Go; go-jose | BSD-3-Clause; Apache-2.0 | OSV em 22/12/2026: nenhuma nessas versões. O go-jose tem histórico de negação de serviço, corrigido antes da v4.1.9 | Sim | Matheus (dono), 2026-12-22 (com o go-oidc) |

Notas:

- Versão fixada no arquivo de lock. Hash verificado quando a ferramenta permitir.
- Pacote sugerido pela IA: confirmar que existe e que o nome não é uma variação enganosa de outro.
- Remover do registro e do projeto as bibliotecas que deixarem de ser usadas.

Condições de uso aprovadas no G2 de 2026-12-20:

- pgx: usar só o protocolo estendido, que é o padrão. Proibido `QueryExecModeSimpleProtocol` (classe de falha da GO-2026-5004). Conexão com `sslmode=verify-full`.
- govulncheck: rodar com `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...`, versão fixada e hash conferido pelo sum.golang.org. **Não** entra no `go.mod` do projeto, para não puxar as dependências dele (`x/tools`, `x/mod`, `x/telemetry`, `go-cmp` e outras) para o go.sum.
- Telemetria do Go: hoje está em `local` (o padrão: grava contadores só neste computador, nada é enviado). Não ligar o envio (`on`).
