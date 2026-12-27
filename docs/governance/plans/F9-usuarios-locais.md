# F9: usuários locais, para empresa sem SSO (2026-12-27)

**G1 e G3 pendentes.** Sem código: mexe em autenticação (zona proibida) e tem migração. A aprovação antecipada da fase 8 não cobre este pedido.

## Pedido do dono
"Quero que para uma empresa que não tem SSO [...] seja criado usuários dentro do próprio sistema. E quando ativar o SSO, esses usuários não vão mais funcionar."

**Muda** a decisão 5 da F8 (só a root troca senha) e o S5 da F5.1 (sem SSO ligado, só a root entra). Desvia do baseline 7 (login centralizado por SSO) enquanto o SSO estiver desligado: exceção a registrar.

## Como funciona
| Situação | Usuário local | Pessoa da Microsoft | Root |
| --- | --- | --- | --- |
| SSO desligado | entra com e-mail e senha | não entra | entra |
| SSO ligado | **não entra**, sessões encerradas | entra | entra |

- **Cadastro:** em Administração > Usuários, "Tipo de acesso": senha do sistema ou Microsoft. O tipo local dispensa o Object ID. Continua exigindo confirmar a identidade.
- **Senha provisória:** o sistema gera e mostra **uma vez** a quem cadastrou; vale 3 dias e a pessoa é obrigada a trocá-la no primeiro acesso. A tela é a mesma da root.
- **Troca e esquecimento:** a pessoa troca em "Meu acesso", com a senha atual. Se esquecer, o administrador gera outra provisória. Não há "esqueci a senha" por e-mail, porque o e-mail ainda é simulado.
- **Regra da senha, bloqueio por tentativas e mensagem genérica:** os mesmos da root e do login atual.
- **Ligar o SSO:** a tela mostra quantos usuários locais vão parar de entrar. Na mesma transação, liga, apaga as senhas locais e encerra as sessões. A conferência também é feita **a cada login**, no servidor; se o estado do SSO não puder ser lido, o login é recusado.
- **Histórico:** projetos, atividades, grupos e registros da pessoa continuam. Para ela voltar pela Microsoft, o administrador informa o Object ID no mesmo cadastro ("Vincular à Microsoft"), e nada se perde.
- **Papéis:** nada muda. Usuário em grupo, grupo com papel. Usuário local novo não vê nada até entrar num grupo.
- **Eventos novos na trilha:** senha provisória gerada, senha alterada, vínculo com a Microsoft, senhas locais encerradas (só ids e quantidade, nunca a senha).
- `PMO_AUTH_MODE=oidc` continua sendo o modo de produção, com ou sem SSO ligado. `simulated` continua só para teste.

## Perguntas ao dono
1. **Se o SSO for desligado depois, os usuários locais voltam?**
   - A (recomendada): não voltam sozinhos; o administrador gera uma senha provisória para cada um. Alterar um dado da conexão já desliga o SSO, e senhas antigas não devem voltar a valer por acidente.
   - B: voltam com a senha antiga.
2. **Segundo fator (MFA) para usuários locais?**
   - A (recomendada): entrega seguinte, com aplicativo autenticador. Até lá, fica como risco aceito.
   - B: junto, nesta entrega, que fica maior.

## Suposições
- S1. Só quem já gerencia usuários (papel Administrador) ou a root cria usuário local.
- S2. Vincular é só de local para Microsoft, nunca o contrário.
- S3. Desligado o SSO, a root continua entrando para gerar as senhas.
- S4. Usuários de exemplo (`seed`) e o modo simulado ficam como estão.

## G3: migração 0022
Testada em PostgreSQL 18 temporário, dentro de uma transação desfeita: colunas e restrições de `pmo.users` idênticas depois da volta; root como usuário local e validade sem senha provisória recusadas pelo banco.

Ida:
```sql
-- Migração 0022: usuários locais, para empresa sem SSO (plano F9).
ALTER TABLE pmo.users
  ADD COLUMN local_login boolean NOT NULL DEFAULT false,      -- entra com senha do próprio sistema
  ADD COLUMN password_expires_at timestamptz NULL,            -- só na senha provisória
  DROP CONSTRAINT users_must_change_only_root,
  ADD CONSTRAINT users_local_not_root CHECK (NOT (local_login AND is_break_glass)),
  ADD CONSTRAINT users_must_change_only_password CHECK (NOT must_change_password OR is_break_glass OR local_login),
  ADD CONSTRAINT users_expiry_only_provisional CHECK (password_expires_at IS NULL OR (local_login AND must_change_password));
```
Volta:
```sql
-- Volta da 0022. Os usuários locais continuam cadastrados, mas perdem a senha e não entram mais.
UPDATE pmo.users SET password_hash = NULL, must_change_password = false, password_expires_at = NULL WHERE local_login;
ALTER TABLE pmo.users
  DROP CONSTRAINT users_expiry_only_provisional,
  DROP CONSTRAINT users_must_change_only_password,
  DROP CONSTRAINT users_local_not_root,
  DROP COLUMN password_expires_at,
  DROP COLUMN local_login,
  ADD CONSTRAINT users_must_change_only_root CHECK (NOT must_change_password OR is_break_glass);
```
Rollback: `pg_dump` antes; depois `migrate down --to 21` com o código anterior. A volta apaga as senhas locais.

## Riscos
- Sem MFA, a senha é a única barreira do usuário local. Mitigações: 14 caracteres, bloqueio, trilha com IP.
- O administrador vê a senha provisória e poderia usá-la antes da pessoa. Mitigações: validade, troca obrigatória e evento com o autor.
- Autenticação pede revisão por outra pessoa (G5).

## Testes previstos
Local entra com SSO desligado e é recusado com ele ligado; sessão aberta cai ao ligar; senha provisória vencida; troca obrigatória trava as outras rotas; vínculo preserva projetos; administrador não gera senha para a root; estado do SSO ilegível recusa; telas em sete tamanhos e dois idiomas.
