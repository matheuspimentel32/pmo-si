# Teste de segurança web: OWASP Top 10 (2025)

Feito pelo assistente em 2026-12-25, sobre o ramo `fase-6` com a 7.2 e a 7.3. **Não substitui a revisão de outra pessoa.** Lista conferida em https://owasp.org/Top10/2025/.

**Como:** o servidor real, num PostgreSQL 18 temporário com dados do seed, atacado pela rede por um script: 1.267 verificações, com 6 usuários, o root e sem login. Somado a isso, leitura do código, `govulncheck` e a suíte de testes. O script não ficou no repositório.

## Falhas encontradas e corrigidas

| # | Risco | Falha | Correção |
| --- | --- | --- | --- |
| 1 | A03 | A máquina compilava com Go 1.26.8, que tem 19 falhas conhecidas que atingem este código | `go.mod` exige 1.26.12; `govulncheck` limpo |
| 2 | A01 | `/lang?next=/<tab>/site` levava a outro site (confirmado no Chrome). Servia para phishing | `safeNext` recusa caracteres de controle |
| 3 | A02 | `/static/` mostrava a lista de arquivos (só imagens e CSS) | Pasta responde 404 |
| 4 | A02 | Faltava o cabeçalho HSTS | Enviado em todas as respostas; vale quando houver HTTPS |

Testes de regressão em `internal/web/hardening_test.go`.

## Resultado por risco

| Risco | Testado | Resultado |
| --- | --- | --- |
| A01 Controle de acesso | Todas as rotas sem login, sem CSRF e com CSRF alheio; administração com 5 usuários sem permissão; leitores tentando gravar em 8 projetos; itens de um projeto pelo endereço de outro; desvios de caminho | Sem falha após a correção 2. **Falta:** rascunho abre para quem tiver o endereço; restrição aprovada em 2026-12-25 (`plans/F7.5-rascunho-restrito.md`) |
| A02 Configuração | Cabeçalhos, métodos HTTP, arquivos internos, listagem | Sem falha após 3 e 4. **Falta:** HTTPS no servidor (G5) |
| A03 Terceiros | `govulncheck`, `go mod verify` | Limpo após a correção 1. **Falta:** rodar sozinho a cada mudança |
| A04 Criptografia | Senhas e sessões no banco, marcas do cookie, TLS obrigatório com o banco | Sem falha. **Falta:** criptografia em repouso (G5) |
| A05 Injeção | HTML, SQL, template, fórmula de planilha, cabeçalho e caminho, em campos e parâmetros | Sem falha |
| A06 Desenho | Aprovar o próprio pedido, aprovador não indicado, 8 decisões simultâneas, valores fora do limite | Sem falha. **Decisão pendente:** root pode aprovar (aceito só no teste) |
| A07 Login | Bloqueio, descoberta de contas por mensagem e por tempo, fixação de sessão, sessão após sair, senha fraca, confirmação de senha | Sem falha. **Riscos abertos:** ver abaixo |
| A08 Integridade | 9 arquivos falsos ou grandes demais, nome malicioso, download | Sem falha. **Falta:** antivírus e ramo protegido (G5) |
| A09 Registro | 11 tipos de evento, dado pessoal ou senha no log | Sem falha. **Falta:** envio real ao SIEM e alertas (G5) |
| A10 Erros | Ids e corpos inválidos, 200 KB num campo, conexão lenta, banco desligado | Sem falha: 503 ou tela de erro sem detalhes, e volta sozinho |

## Riscos abertos do login

- **Sem limite por origem:** 25 tentativas em contas diferentes passaram. O bloqueio é só por conta. Com o Entra ID, a Microsoft cuida disso; sobra a conta root.
- **Bloqueio de propósito:** quem souber o e-mail trava uma conta por 15 minutos, inclusive a root. Proposta: limitar por origem no proxy e liberar o login do root só para a rede interna (G5).

## Não testado

Login pelo Entra ID num tenant real, HTTPS e proxy, backup, o servidor da empresa e carga alta. A rota `/admin/login-microsoft` não existe no modo simulado: só os testes automáticos a cobrem.
