# O que falta para o Gate 5 (uso na empresa)

Levantado em 2026-12-21 e revisto em 2026-12-30, no encerramento da fase de teste. A lista só tem o que ainda falta: tudo depende de decisão, credencial ou infraestrutura do dono.

- [ ] Login real pelo Microsoft Entra ID (OIDC), com MFA. Hoje é simulado e o servidor recusa subir assim fora do teste. Plano: `plans/F5.1-login-entra-id.md` (código completo, com tela de configuração; G4 aprovado em 2026-12-22; falta testar num tenant real)
- [ ] Servidor web com HTTPS e criptografia em repouso no banco
- [ ] Envio real de e-mail, Teams e SIEM, com endereço e credencial fora do repositório
- [ ] Backup na AWS e teste de restauração (procedimento em `docs/setup/instalacao-restauracao.md`, ensaiado só com dados sintéticos)
- [ ] Revisão de segurança por outra pessoa, começando por: permissões (`internal/project/rules.go`, `plan_rules.go`, `deps.go`, `approver.go`, `duplicate.go`, `requests.go`, `scan.go`), sessão (`internal/web/session.go`) exclusão de usuário (`DeleteUser` em `internal/identity/store.go`) e usuários locais com MFA (`internal/auth/local.go`, `pgmfa.go`, `internal/mfa`, `internal/web/handlers_mfa.go`)
- [ ] Rever as exceções aceitas no teste: root pode aprovar projetos de outras pessoas (os próprios, não, desde a F11); permissões do root fixas no código; root sem MFA, com senha em cofre; senha inicial fixa do root, aceita de qualquer origem até a troca (F5.2); agente de IA direto no WSL
- [ ] Usuários locais (F9), se a empresa não tiver SSO: aceitar a exceção ao login centralizado (`risk-impact.md`, seção 5.1); testar o cadastro com um celular real; relógio do servidor sincronizado; avaliar chave de segurança (WebAuthn), porque o código de 6 dígitos não protege contra página falsa
- [ ] Datas pelo `Intl` do navegador (spec §10): hoje são formatadas no servidor, porque a página não usa JavaScript
- [ ] Validar com o responsável pela privacidade: nome, e-mail e login corporativos são dados pessoais (LGPD); logs mantidos sem prazo; tempo de vida das cópias de segurança, que guardam o nome de quem foi excluído
- [ ] Conferir as telas num celular e numa TV reais
- [ ] Proteção do ramo `main` no GitHub (o repositório remoto já existe e é privado)
- [ ] Evidências (F6): instalar o ClamAV no servidor da empresa (`docs/setup/clamav.md`; no ambiente de teste já está ativo) e decidir sobre PDF com senha e sobre o nome do arquivo recusado na trilha (`risk-impact.md`, seção 5.5); decidir o que fazer com pedido de exclusão de dado pessoal numa evidência, que hoje não se apaga; medir o crescimento do banco e do backup
- [ ] Segurança web (`owasp-web.md`): limitar tentativas de login por origem no proxy; restringir o login do root à rede interna; rodar testes e `govulncheck` a cada mudança
- [ ] Monitoramento: apontar o balanceador para `/health` (`plans/F7.3-saude-servidor.md`) e avisar a equipe quando falhar
