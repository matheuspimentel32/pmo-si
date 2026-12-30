# Envio de e-mail pelo Microsoft Entra ID (F15)

Quem envia é um **registro de aplicativo** (App registration) do Entra ID. O aplicativo empresarial (Enterprise application) aparece sozinho quando o registro é criado: não é preciso criar outro.

1. Em **Registros de aplicativo**, crie um aplicativo e, em **Certificados e segredos**, um client secret (copie a coluna Valor).
2. Em **Permissões de API**, inclua **Microsoft Graph > Permissões de aplicativo > Mail.Send** e conceda o consentimento do administrador.
3. No PMO SI, em **Administração > Envio de e-mail**, preencha os dados, salve, envie um teste e ligue.

Recomendado: um aplicativo só para o e-mail, separado do login, e uma caixa compartilhada como remetente. O servidor precisa de saída HTTPS para `login.microsoftonline.com` e `graph.microsoft.com`.

## Limitar o aplicativo a uma caixa

**`Mail.Send` permite enviar por qualquer caixa da empresa.** Para limitar à caixa do PMO SI, o administrador do Exchange Online usa o RBAC para aplicativos:

1. `New-ServicePrincipal`, com o Application ID e o Object ID da tela **Aplicativos empresariais** (não a de registros).
2. `New-ManagementScope`, com um filtro que alcance só a caixa remetente.
3. `New-ManagementRoleAssignment -App <Application ID> -Role "Application Mail.Send" -CustomResourceScope <nome do escopo>`.
4. **Retire o `Mail.Send` do Entra ID.** Enquanto ele existir, as duas permissões se somam e o limite não vale.

A mudança leva de 30 minutos a 2 horas. Confira com `Test-ServicePrincipalAuthorization` e envie um novo teste pela tela. Referência: https://learn.microsoft.com/en-us/exchange/permissions-exo/application-rbac

## Como funciona

- Só saem os alertas gerados depois de ligar, até 25 por minuto. Cada pessoa escolhe os seus em **Meus alertas**.
- **Administração > Alertas gerados** mostra a situação e o motivo de cada falha. "Enviado" quer dizer aceito pela Microsoft, não entregue.
- Falha temporária: nova tentativa por 24 horas. Destinatário recusado: não repete.
- O client secret fica em `PMO_SECRETS_DIR`, fora do banco e do backup. Depois de restaurar em outro servidor, informe-o de novo. A visão geral da Administração avisa 30 dias antes do vencimento.
