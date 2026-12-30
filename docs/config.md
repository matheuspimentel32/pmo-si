# Configuração (variáveis de ambiente)

Nenhum valor secreto fica no repositório. Crie o seu `.env` fora do controle de versão (ele já está no `.gitignore`) e carregue-o no shell antes de rodar: `set -a; . ./.env; set +a`.

| Variável | Obrigatória | Exemplo de formato (sem senha real) | Uso |
| --- | --- | --- | --- |
| `PMO_ENV` | sim | `test` ou `production` | Login simulado, `seed` e `migrate down` só funcionam com `test` |
| `PMO_AUTH_MODE` | para `serve` | `simulated` ou `oidc` | `oidc` é o modo de produção, com ou sem o login da Microsoft ligado (tela **Administração > Login da Microsoft**). Com `simulated` fora de `test`, o servidor recusa subir |
| `PMO_SECRETS_DIR` | para `install` e `serve` | `/home/matheus/.config/pmo-si/secrets` | Pasta do identificador da instalação, dos client secrets (login e e-mail) e da chave do MFA (`mfa-key`), fora do repositório e com `chmod 700`. O servidor recusa subir se outros usuários puderem ler |
| `PMO_LISTEN_ADDR` | não | `127.0.0.1:8080` (padrão) | Endereço do servidor HTTP |
| `PMO_TRUSTED_PROXIES` | só atrás de proxy | `10.0.0.5/32,10.0.0.6/32` | Endereços dos proxies na frente do servidor. Só deles o `X-Forwarded-For` é aceito para gravar o IP de origem na trilha de auditoria. Sem ela, atrás de um proxy, a trilha mostra o IP do proxy |
| `PMO_CLAMAV_ADDR` | para aceitar arquivo de evidência | `/run/clamav/clamd.ctl` ou `127.0.0.1:3310` | Endereço do antivírus (`clamd`), só neste computador. Sem ela, o servidor sobe e recusa todo arquivo de evidência. Instalação: `docs/setup/clamav.md` |
| `PMO_DATABASE_URL` | para `install`, `serve`, `seed`, `break-glass` | `postgres://pmo_app:<senha>@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=/home/matheus/.config/pmo-si/root.crt` | Usuário sem DDL |
| `PMO_MIGRATE_DATABASE_URL` | para `install` e `migrate` | o mesmo, com `pmo_migrator` | Usuário com DDL |
| `PMO_TEST_DATABASE_URL` | para testes de integração | o mesmo, banco `pmo_si_test`, usuário `pmo_app` | Sem ela, `internal/itest` é pulado |
| `PMO_TEST_MIGRATE_DATABASE_URL` | para testes de integração | o mesmo, banco `pmo_si_test`, usuário `pmo_migrator` | **Os testes apagam e recriam o schema do `pmo_si_test`** |
| `PMO_TEST_CLAMAV_ADDR` | não | `/run/clamav/clamd.ctl` | Testes com o ClamAV de verdade. Sem ela, essa parte aparece como SKIP |

Regras conferidas no código: `sslmode=verify-full` e `sslrootcert` são obrigatórios; `default_query_exec_mode` na URL é recusado (condição do G2).

## Comandos

```
pmo-si install                    # banco novo ou backup restaurado: migra, senha inicial do root, encerra todas as sessões
pmo-si migrate up
pmo-si seed                       # só PMO_ENV=test; gera senhas novas e mostra uma vez
pmo-si break-glass reset          # cria o root ou troca a senha (gerada, 32 caracteres); derruba sessões do root; troca obrigatória no próximo acesso
pmo-si serve
pmo-si migrate down --to 0 --confirm-destroy   # só PMO_ENV=test; apaga tudo da 0001
```

## Senha do root

A conta root (`root@pmo-si.invalid`) não tem MFA. Depois do `install`, a senha inicial é **`root`**; depois do `break-glass reset`, é a gerada, que aparece uma vez. As duas são provisórias: no acesso seguinte, o sistema só deixa trocar a senha ou sair. **Guarde a senha escolhida num cofre de senhas.** Libere a rede só depois da troca. Passo a passo e restauração: `docs/setup/instalacao-restauracao.md`. Regra: no mínimo 14 caracteres, com maiúscula, minúscula, número e caractere especial. Trocar depois de cada uso, em **Meu acesso > Trocar a senha** (pede a senha atual e encerra as outras sessões do root).

## Login pelo Entra ID (`PMO_AUTH_MODE=oidc`)

1. Crie a pasta: `mkdir -p -m 700 ~/.config/pmo-si/secrets`. Rode `install`, suba o servidor e troque a senha do root.
2. Entre com a conta root e cadastre a primeira pessoa, com o Object ID do Entra ID, num grupo com o papel Administrador.
3. Em **Administração > Login da Microsoft**, preencha os dados, salve, teste com essa pessoa e ligue. A tela traz os passos do Entra ID.

O client secret fica só na pasta acima, fora do banco e do backup. Depois de restaurar em outro servidor, cole o segredo de novo. O proxy não deve gravar nos logs a parte da URL depois do `?` em `/sso/microsoft/`.

## Envio de e-mail (F15)

Não tem variável de ambiente: configure em **Administração > Envio de e-mail**. Passo a passo: `docs/setup/email.md`.

## Usuários locais, para empresa sem SSO (F9)

Com `PMO_AUTH_MODE=oidc` e o login da Microsoft **desligado**, entram a root e os usuários locais (e-mail, senha e código do aplicativo autenticador). Com ele **ligado**, os locais não entram e as sessões deles são encerradas; ao desligar, voltam a entrar.

1. Suba o servidor, troque a senha do root e confira se o relógio do servidor está sincronizado: o código do aplicativo depende da hora.
2. Em **Administração > Usuários > Novo usuário**, escolha **Senha do sistema**. A senha provisória aparece uma vez e vale 3 dias. Entregue só à pessoa, por um canal seguro.
3. Ponha a pessoa num grupo. No primeiro acesso, ela troca a senha e cadastra o aplicativo.
4. Esqueceu a senha ou perdeu o celular: **Redefinir acesso**, no cadastro da pessoa, depois de confirmar quem está pedindo.
5. Quem sai da empresa precisa ser **desativado no PMO SI**, mesmo com o login da Microsoft ligado: se ele for desligado, os locais ativos voltam a entrar.

**Não apague `PMO_SECRETS_DIR/mfa-key`.** O `serve` cria esse arquivo na primeira vez. Sem ele, os códigos de todos os usuários locais deixam de funcionar e é preciso redefinir o acesso de cada um. Se o log mostrar `mfa_key_created` num servidor que já tinha usuários locais, o arquivo se perdeu.
