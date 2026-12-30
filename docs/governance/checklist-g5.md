# O que falta para o Gate 5 (uso na empresa)

Levantado em 2026-12-21 e revisto em 2026-12-30 com as decisões do dono sobre a versão inicial. **O programa não tem aprovação central de uso:** cada empresa avalia o sistema e decide se usa (decisão do dono, 2026-12-30). Na empresa do dono, ele, como DPO, aprova o uso. Deploy: `docs/setup/aws.md`.

## Decidido pelo dono em 2026-12-30

Não reabrir sem pedido dele.

- **Root sem MFA: definitivo.** Senha longa e complexa, guardada no cofre de cada empresa.
- **Primeiro acesso:** a root entra primeiro e configura o login da Microsoft ou cria usuários locais. Já funciona assim; ensaiado em modo produção. Usuários locais aceitos como alternativa ao SSO (`risk-impact.md`, seção 5.1).
- **Revisão de segurança:** o dono informou que já fez as revisões.
- **Telas em celular e TV reais:** testadas pelo dono.
- **Datas formatadas no servidor:** ficam assim na versão inicial, diferente da spec §10 (`Intl`). Não impede o uso.
- **Correções depois da liberação:** a empresa abre uma issue.

## Na implantação, por conta de cada empresa

- [ ] HTTPS no balanceador e criptografia em repouso no banco
- [ ] ClamAV no mesmo servidor do PMO SI (`docs/setup/clamav.md`)
- [ ] Trocar a senha inicial da root **antes** de liberar o servidor na rede
- [ ] Testar o login da Microsoft no tenant da empresa (o código nunca rodou num tenant real) ou o cadastro do autenticador com um celular real
- [ ] Backup na AWS e teste de restauração
- [ ] Balanceador apontado para `/health` e aviso à equipe quando falhar
- [ ] Limite de tentativas de login por origem no WAF ou proxy
- [ ] Avaliação do DPO da empresa: dados pessoais (nome, e-mail e login), logs sem prazo, cópias de segurança e pedido de exclusão numa evidência, que hoje não se apaga
- [ ] Decidir sobre PDF com senha e sobre o nome do arquivo recusado na trilha (`risk-impact.md`, seção 5.5)

## Falta desenvolver

- [ ] Envio real de e-mail, com configuração na Administração. Hoje os alertas só aparecem na tela e o banco não aceita outro estado além de "simulado": pede plano (G1) e migração (G3). Teams e SIEM estão na mesma situação

## GitHub

- Sem proteção do ramo `main`: o repositório é privado, o GitHub só libera isso em plano pago, e o dono decidiu não contratar (2026-12-30)
