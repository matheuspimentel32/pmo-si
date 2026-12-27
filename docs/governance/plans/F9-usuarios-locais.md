# F9: usuários locais com MFA, para empresa sem SSO (2026-12-27)

**G1 e G3 aprovados pelo dono em 2026-12-27** ("aprovo o plano F9 e a migração 0022, pode codificar"). Código completo; **G4 aprovado em 2026-12-27**, com os riscos aceitos.

## Pedido do dono
"Quero que para uma empresa que não tem SSO [...] seja criado usuários dentro do próprio sistema. E quando ativar o SSO, esses usuários não vão mais funcionar."

**Muda** a decisão 5 da F8 (só a root troca senha) e o S5 da F5.1 (sem SSO ligado, só a root entra). Desvia do baseline 7 (login centralizado por SSO) enquanto o SSO estiver desligado: exceção a registrar.

## Como funciona
| Situação | Usuário local | Pessoa da Microsoft | Root |
| --- | --- | --- | --- |
| SSO desligado | entra com e-mail, senha e código do aplicativo | não entra | entra |
| SSO ligado | **não entra**, sessões encerradas | entra | entra |
| SSO desligado de novo | **volta a entrar**, com a mesma senha e o mesmo aplicativo | não entra | entra |

- **Cadastro:** em Administração > Usuários, "Tipo de acesso": senha do sistema ou Microsoft. O tipo local dispensa o Object ID. Continua exigindo confirmar a identidade.
- **Senha provisória:** o sistema gera e mostra **uma vez** a quem cadastrou; vale 3 dias e a pessoa é obrigada a trocá-la no primeiro acesso. A tela é a mesma da root.
- **MFA obrigatório:** código de 6 dígitos de aplicativo autenticador (TOTP, RFC 6238; Microsoft Authenticator, Google Authenticator e outros). Só com a biblioteca padrão do Go, sem dependência nova.
  - Primeiro acesso: senha provisória → senha nova → cadastro do aplicativo, por QR code ou chave digitada → código para confirmar. Antes disso, só essas telas e o sair funcionam.
  - Depois: senha e código a cada login, e também para confirmar a identidade em ação de administrador.
  - Cada código vale uma vez. Código errado conta no mesmo bloqueio da senha; o contador só zera depois do código certo.
  - O segredo é cifrado no banco, e a chave fica em arquivo do servidor. O backup do banco sozinho não basta para gerar códigos.
- **Esqueceu a senha ou perdeu o celular:** o administrador usa "Redefinir acesso", que gera outra senha provisória, apaga o MFA e encerra as sessões. É uma ação só, para ninguém cadastrar outro celular com a senha antiga. Não há recuperação por e-mail, porque o e-mail ainda é simulado.
- **Troca de senha:** em "Meu acesso", com a senha atual e o código.
- **Regra da senha, bloqueio por tentativas e mensagem genérica:** os mesmos da root e do login atual.
- **Ligar o SSO:** a tela mostra quantos usuários locais vão parar de entrar; na mesma transação, liga e encerra as sessões deles. Senha e MFA ficam guardados. A conferência é feita **a cada login e a cada requisição**, no servidor; se o estado do SSO não puder ser lido, o acesso é recusado.
- **Desligar o SSO:** os locais voltam a entrar. Alterar um dado da conexão também desliga o SSO; a tela avisa que os locais voltam. Falha da Microsoft ou client secret ausente **não** os traz de volta.
- **Histórico:** projetos, atividades, grupos e registros da pessoa continuam. Para ela voltar pela Microsoft, o administrador informa o Object ID no mesmo cadastro ("Vincular à Microsoft"), e nada se perde. O vínculo apaga a senha e o MFA locais: essa pessoa não volta a ser local.
- **Papéis:** nada muda. Usuário em grupo, grupo com papel. Usuário local novo não vê nada até entrar num grupo.
- **Eventos novos na trilha:** acesso redefinido, senha alterada, MFA cadastrado, código recusado, vínculo com a Microsoft, usuários locais bloqueados ou liberados pelo SSO (só ids e quantidade, nunca senha, código ou segredo).
- `PMO_AUTH_MODE=oidc` continua sendo o modo de produção, com ou sem SSO ligado. `simulated` continua só para teste.

## Decisões do dono (2026-12-27)
1. SSO desligado depois: "sim, eles voltam".
2. "MFA sim, obrigatório": nesta entrega.

## Suposições
- S1. Só quem já gerencia usuários (papel Administrador) ou a root cria usuário local.
- S2. Vincular é só de local para Microsoft, nunca o contrário.
- S3. Desligado o SSO, a root continua entrando para gerar as senhas.
- S4. No modo simulado (o da 8080), os usuários locais também funcionam, com MFA, para o dono testar. Os de exemplo (`seed`) continuam sem MFA e só existem em teste.
- S5. A root continua sem MFA, como hoje. O baseline pede MFA nela: risco já aberto, fora deste pedido.
- S6. O QR code é desenhado pelo próprio sistema em SVG, sem biblioteca, e conferido com um leitor independente nos testes. A chave digitada fica sempre visível como alternativa.
- S7. Banco restaurado em outro servidor sem o arquivo da chave: o administrador redefine o acesso de cada um.

## G3: migração 0022
Testada em PostgreSQL 18 temporário: ida, volta com schema idêntico e ida de novo, com um usuário local gravado pelo `pmo_app`. O banco recusou a root como usuário local e um segredo fora do tamanho.

Ida:
```sql
-- Migração 0022: usuários locais com MFA, para empresa sem SSO (plano F9).
ALTER TABLE pmo.users
  ADD COLUMN local_login boolean NOT NULL DEFAULT false,      -- entra com senha do próprio sistema
  ADD COLUMN password_expires_at timestamptz NULL,            -- só na senha provisória
  DROP CONSTRAINT users_must_change_only_root,
  ADD CONSTRAINT users_local_not_root CHECK (NOT (local_login AND is_break_glass)),
  ADD CONSTRAINT users_must_change_only_password CHECK (NOT must_change_password OR is_break_glass OR local_login),
  ADD CONSTRAINT users_expiry_only_provisional CHECK (password_expires_at IS NULL OR (local_login AND must_change_password));

-- Segredo do aplicativo autenticador, cifrado (AES-256-GCM). A chave fica num arquivo do servidor, fora do banco e do backup.
CREATE TABLE pmo.user_mfa (
  user_id      bigint PRIMARY KEY REFERENCES pmo.users(id) ON DELETE RESTRICT,
  secret_enc   bytea NOT NULL CHECK (octet_length(secret_enc) = 48),  -- nonce 12 + segredo 20 + autenticação 16
  confirmed_at timestamptz NULL,                                      -- vazio = cadastro ainda não confirmado
  last_step    bigint NOT NULL DEFAULT 0 CHECK (last_step >= 0),      -- impede usar o mesmo código duas vezes
  created_at   timestamptz NOT NULL DEFAULT now()
);
GRANT SELECT, INSERT, UPDATE, DELETE ON pmo.user_mfa TO pmo_app;

-- Senha conferida, código ainda não: a sessão só abre a tela do código e o sair.
ALTER TABLE pmo.sessions ADD COLUMN mfa_pending boolean NOT NULL DEFAULT false;
```
Volta:
```sql
-- Volta da 0022. Os usuários locais continuam cadastrados, mas perdem a senha e o MFA e não entram mais.
-- As sessões deles são encerradas: sem a coluna, uma sessão à espera do código viraria sessão completa.
DELETE FROM pmo.sessions s USING pmo.users u WHERE u.id = s.user_id AND (u.local_login OR s.mfa_pending);
ALTER TABLE pmo.sessions DROP COLUMN mfa_pending;
DROP TABLE pmo.user_mfa;
UPDATE pmo.users SET password_hash = NULL, must_change_password = false, password_expires_at = NULL WHERE local_login;
ALTER TABLE pmo.users
  DROP CONSTRAINT users_expiry_only_provisional,
  DROP CONSTRAINT users_must_change_only_password,
  DROP CONSTRAINT users_local_not_root,
  DROP COLUMN password_expires_at,
  DROP COLUMN local_login,
  ADD CONSTRAINT users_must_change_only_root CHECK (NOT must_change_password OR is_break_glass);
```
Rollback: `pg_dump` antes; depois `migrate down --to 21` com o código anterior. A volta apaga as senhas e o MFA dos locais e encerra as sessões deles.

## Riscos
- Desligar o SSO reabre a entrada de todos os locais ativos, inclusive de quem já saiu da empresa. Mitigações: MFA, aviso na tela com a quantidade, evento; quem sai precisa ser desativado no PMO SI.
- TOTP não protege contra página falsa que pede senha e código na hora. A troca por chave de segurança (WebAuthn) fica para depois.
- Código próprio de TOTP e de QR code. Mitigações: vetores de teste da RFC 6238 e leitor independente.
- O administrador vê a senha provisória e poderia usá-la antes da pessoa. Mitigações: validade, troca obrigatória e evento com o autor.
- Autenticação pede revisão por outra pessoa (G5).

## Testes previstos
Local entra com SSO desligado e é recusado com ele ligado; sessão aberta cai ao ligar; senha provisória vencida; troca obrigatória trava as outras rotas; SSO desligado de novo libera; código repetido, vencido ou errado é recusado e bloqueia; sessão sem código não abre nenhuma outra rota; vetores da RFC 6238; QR code lido por leitor independente; vínculo preserva projetos; administrador não gera senha para a root; estado do SSO ilegível recusa; telas em sete tamanhos e dois idiomas.
