# PMO SI

Governança: seguir docs/governance/baseline.md, em toda sessão. Gates: docs/governance/gate-log.md (leia antes de agir e diga em que gate estamos).
Especificação: docs/spec.md (se não existir, pergunte o que construir antes de qualquer outra coisa e salve a resposta lá).

## Stack
- Linguagem e runtime: Go (biblioteca padrão; html/template com escape automático)
- Banco: PostgreSQL (único banco permitido). TLS na conexão
- Dependências: só pgx (G2). Biblioteca nova só após Gate 2 (docs/governance/dependency-register.md)

## Comandos
- build: `go build ./...`
- test: `go test ./...` (integração em `internal/itest` usa `PMO_TEST_DATABASE_URL` e `PMO_TEST_MIGRATE_DATABASE_URL`; sem elas aparece SKIP)
- lint e typecheck: `gofmt -l .` (saída vazia) e `go vet ./...`
- vulnerabilidades: `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...`

## Convenções
- Funções pequenas e simples; clareza antes de abstração
- Todo código novo tem teste
- Entrada externa e saída de IA são não confiáveis: validar
- SQL sempre parametrizado
- Logs: autenticação, mudança de permissão e acesso a dados relevantes, com data, ator e resultado. Nunca segredos nem dados pessoais

## Acesso
- SSO com RBAC: usuário em grupo, grupo com papel, papel com permissões. Nada direto ao usuário
- Conta break glass local, fora do SSO. No teste individual, a root local cumpre o papel

## Interface web (baseline 7.1, em toda tela)
- Botão no canto superior direito: Português (Brasil) e English (US), com bandeira em SVG. Textos só nos dois dicionários
- Favicon SVG original do projeto. Responsivo: celular (vertical e horizontal), tablet, notebook, desktop, monitor grande e TV. Sem rolagem horizontal

## Zonas proibidas (propor plano e pedir aprovação antes de tocar)
- Autenticação, autorização e permissões
- Migrações de schema (exigir SQL de ida, de volta e rollback: Gate 3)
- .env, segredos e credenciais

## Regras de trabalho
- Somente dados sintéticos. Nunca dados reais ou da empresa
- Uma funcionalidade por sessão. Plano antes de código (Gate 1), com suposições listadas
- Mostrar o diff e resumir riscos antes de eu aceitar (Gate 4)
- Em caso de dúvida: propor duas opções e perguntar
- Após três tentativas sem sucesso: parar e resumir o estado para uma nova sessão

## Economia de tokens (baseline 7.2)
- Ler só este arquivo, o gate-log e o plano da funcionalidade. Nunca colar log inteiro
- Ao fim de cada funcionalidade, gravar estado, decisões e próximo passo no gate-log e sugerir /clear

## Compact instructions
Ao compactar, preservar: decisões de gate, arquivos alterados, testes e próximo passo.
