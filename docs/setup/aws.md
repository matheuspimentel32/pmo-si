# Deploy na AWS

Roteiro para a primeira instalação: um servidor Linux (EC2), PostgreSQL 18 no RDS e o HTTPS no balanceador (ALB). Variáveis em `docs/config.md`.

Ensaiado em 2026-12-30 em modo produção, com banco vazio, na máquina de desenvolvimento: instalação, primeiro acesso da root, usuário local com MFA, `/health`, IP de origem atrás de proxy e antivírus. **Na AWS ainda não foi testado.**

## 1. O que o servidor precisa ter

| Item | Detalhe |
| --- | --- |
| Programa | Um arquivo só: `CGO_ENABLED=0 go build -o pmo-si ./cmd/pmo-si`. Telas e migrações vão dentro dele |
| **ClamAV** | Dependência obrigatória para aceitar arquivo de evidência. Fica no **mesmo servidor** (`clamav.md`). Reserve 2 GB de memória livre e saída para `database.clamav.net` |
| PostgreSQL | Banco, usuários e schema: `postgres-local.md`, seção 3. No RDS, ligue a criptografia em repouso ao criar a instância: depois não dá para só ligar |
| Certificado do banco | Baixe o pacote de certificados do RDS na documentação da AWS e aponte `sslrootcert` para ele. O endereço na URL é o do RDS, sem apelido, porque o nome é conferido |
| `PMO_SECRETS_DIR` | Pasta em disco **persistente**. Guarda a chave do MFA e os segredos do login e do e-mail. Em contêiner sem volume, ela some a cada troca e o sistema não sobe |
| Relógio | Sincronizado: o código do MFA depende da hora |

## 2. Configuração

`/etc/pmo-si/pmo-si.env`, do root do Linux, com `chmod 600`. Caractere especial na senha do banco precisa ser codificado na URL (`@` vira `%40`).

```
PMO_ENV=production
PMO_AUTH_MODE=oidc
PMO_LISTEN_ADDR=0.0.0.0:8080
PMO_TRUSTED_PROXIES=<redes das sub-redes do ALB, ex.: 10.0.1.0/24,10.0.2.0/24>
PMO_CLAMAV_ADDR=/run/clamav/clamd.ctl
PMO_SECRETS_DIR=/var/lib/pmo-si/secrets
PMO_DATABASE_URL=postgres://pmo_app:<senha>@<endereço do RDS>:5432/pmo_si?sslmode=verify-full&sslrootcert=/etc/pmo-si/rds.pem
```

`PMO_AUTH_MODE=oidc` é o modo de produção, com ou sem Microsoft. `PMO_MIGRATE_DATABASE_URL` só é usada no `install` e no `migrate`: não a deixe neste arquivo.

`/etc/systemd/system/pmo-si.service`:

```
[Unit]
Description=PMO SI
After=network-online.target clamav-daemon.service
Wants=network-online.target

[Service]
User=pmo-si
EnvironmentFile=/etc/pmo-si/pmo-si.env
ExecStart=/usr/local/bin/pmo-si serve
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/pmo-si

[Install]
WantedBy=multi-user.target
```

## 3. Primeira subida

1. Ainda **sem** o servidor no ALB, rode `pmo-si install` com o usuário `pmo-si` e as variáveis da seção 2, mais `PMO_MIGRATE_DATABASE_URL`.
2. Suba o serviço e abra um túnel até ele (SSM ou SSH) para acessar `http://localhost:8080`. Use Chrome, Edge ou Firefox.
3. Entre com `root@pmo-si.invalid`, senha `root`. O sistema obriga a trocar a senha na hora. Guarde a nova no cofre.
4. **Só depois da troca**, ponha o servidor no ALB. Antes dela, quem alcançar o servidor entra como root.
5. Com a root, escolha um caminho em **Administração**:
   - **Login da Microsoft:** cadastre a primeira pessoa num grupo com o papel Administrador, preencha, teste e ligue.
   - **Usuários locais:** Usuários > Novo usuário > Senha do sistema. A pessoa troca a senha e cadastra o autenticador no primeiro acesso.
6. Em **Administração > Antivírus**, confira a situação **Ativo**.

## 4. Balanceador

- Ouvinte HTTPS na 443 com o certificado da empresa; a 80 só redireciona para a 443. Destino: HTTP na 8080.
- O grupo de segurança do servidor aceita a 8080 **só** do ALB. O tráfego entre os dois não é cifrado: mantenha em sub-rede privada.
- Verificação de saúde: caminho `/health`, código `200`. Responde `503` se o banco não responder em 2 segundos.
- Limite de tentativas de login por origem: regra de taxa no AWS WAF para `/login`. O bloqueio por conta já existe no sistema.
- Se ligar os logs de acesso do ALB, restrinja o bucket: eles gravam a URL inteira, inclusive o código temporário de `/sso/microsoft/`.

## 5. Depois

- Backup: snapshot do RDS e teste de restauração (`instalacao-restauracao.md`). Depois de restaurar, rode sempre o `install`.
- Versão nova: faça o backup, pare o serviço, troque o arquivo, rode `pmo-si migrate up` e suba de novo. Não rode o `install` numa atualização: ele encerra as sessões e volta a senha da root para a inicial.
- E-mail: `email.md`. O servidor precisa de saída HTTPS para a Microsoft. Teams e SIEM ainda são simulados.
