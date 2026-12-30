# F15: envio real de e-mail pelo Microsoft Graph (2026-12-30)

**G1 e G3 autorizados pelo dono em 2026-12-30** ("tem a minha aprovação para executar já esse desenvolvimento"), depois de avisado de que haveria migração. Zona proibida tocada: migração 0027. Login, permissões e sessão não mudam. Sem biblioteca nova.

## O que muda
- **Administração > Envio de e-mail:** endereço do PMO SI, tenant, aplicativo, segredo, vencimento e caixa remetente. Botões para testar e ligar. O passo a passo na tela tem três linhas.
- Os alertas que já vão para a caixa de saída passam a ser enviados, um por pessoa, no idioma dela, com link para o item.
- **Alertas gerados** mostra a situação de cada e-mail. Teams e SIEM continuam em simulação.

## Como
- Aplicativo do Entra ID (**Registro de aplicativo**), permissão de aplicativo `Mail.Send`, token por `client_credentials` e `POST /users/{caixa}/sendMail`. Só biblioteca padrão.
- Conferido na documentação da Microsoft em 2026-12-30: `202` quer dizer aceito, não entregue; `429` traz `Retry-After`.

## Suposições
- S1. Permissão exigida: `admin.params.manage`, a mesma dos alertas, com a senha de novo. Nenhuma permissão nova.
- S2. O segredo fica em arquivo em `PMO_SECRETS_DIR`, como o do login. Nunca no banco, em log ou em tela.
- S3. Ligar exige um teste aceito pela Microsoft com os dados atuais. Mudar tenant, aplicativo, segredo ou remetente desliga até novo teste, por gatilho no banco.
- S4. Ao ligar, só saem os alertas gerados dali em diante.
- S5. O título do projeto só vai no corpo, nunca no assunto, e só se quem recebe ainda puder ver o projeto na hora do envio.
- S6. Até 25 e-mails por minuto, porque o Exchange Online limita a caixa a 30.
- S7. Falha temporária: nova tentativa em 5 minutos, com intervalo crescente até 1 hora, por 24 horas. Destinatário recusado: não tenta de novo.
- S8. Se o servidor cair entre enviar e registrar, a pessoa pode receber o mesmo e-mail duas vezes. É preferível a não receber.
- S9. Pessoa desativada ou excluída antes do envio não recebe.

## Migração 0027 (G3)
Ida: `migrations/0027_envio_email.up.sql`. Volta: `0027_envio_email.down.sql`. Cria `mail_settings` (linha única) e `mail_deliveries` (situação de cada envio). Nenhuma tabela existente muda: `outbox` continua sem alteração nem exclusão.

**Rollback:** desligar o envio na tela já para tudo. Para voltar o banco, `pg_dump` antes e `migrate down --to 26` (só em teste): perde a configuração e a situação dos envios; os alertas ficam.

## Riscos
Em `risk-impact.md`, seção 5.6. O principal: `Mail.Send` permite enviar por **qualquer** caixa da empresa, até ser limitada no Exchange (`docs/setup/email.md`).
