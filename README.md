# PMO SI

Sistema de gestão de projetos da área de Segurança da Informação: cadastro, aprovação, etapas, atividades, impedimentos, evidências e painel da equipe, em português e inglês.

**A instalação cria só a conta root.** Não há usuário, grupo nem projeto de exemplo.

## 1. O que preparar

| Item | Necessário |
| --- | --- |
| Servidor | Linux, com o relógio sincronizado. Go 1.26.12 para compilar |
| Banco | PostgreSQL 18, com TLS |
| Antivírus | ClamAV no mesmo servidor, com 2 GB de memória livre. Sem ele, o sistema funciona, mas recusa arquivos de evidência |
| Endereço | Proxy ou balanceador com HTTPS na frente do sistema |
| Cofre | Lugar seguro para as senhas |

## 2. Compilar

```bash
git clone https://github.com/matheuspimentel32/pmo-si.git
cd pmo-si
CGO_ENABLED=0 go build -o pmo-si ./cmd/pmo-si
```

O resultado é um arquivo só, com as telas e as migrações dentro. O repositório usa SHA-256: é preciso Git 2.30 ou mais novo.

## 3. Preparar o banco

Siga [docs/setup/postgres-local.md](docs/setup/postgres-local.md), seções 1 a 3: certificado, acesso, usuários, banco e schema. O banco `pmo_si_test` só é necessário para rodar os testes.

| Usuário do banco | Quem usa |
| --- | --- |
| `pmo_migrator` | Só a instalação e as atualizações |
| `pmo_app` | O sistema, todo o tempo. Não altera a estrutura |

## 4. Configurar

Crie a pasta dos segredos, em disco que não se perca, e o arquivo `.env`, que nunca vai para o Git:

```bash
mkdir -p -m 700 ~/.config/pmo-si/secrets
umask 077; nano .env
```

```
PMO_ENV=production
PMO_AUTH_MODE=oidc
PMO_SECRETS_DIR=/home/USUARIO/.config/pmo-si/secrets
PMO_CLAMAV_ADDR=/run/clamav/clamd.ctl
PMO_DATABASE_URL='postgres://pmo_app:SENHA@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=/home/USUARIO/.config/pmo-si/root.crt'
PMO_MIGRATE_DATABASE_URL='postgres://pmo_migrator:SENHA@localhost:5432/pmo_si?sslmode=verify-full&sslrootcert=/home/USUARIO/.config/pmo-si/root.crt'
```

- `oidc` é o modo de uso real, com ou sem o login da Microsoft.
- As aspas são necessárias. Caractere especial na senha precisa ser codificado: `@` vira `%40`.
- Sem o ClamAV instalado, retire a linha `PMO_CLAMAV_ADDR`.
- Atrás de proxy, defina também `PMO_TRUSTED_PROXIES`. Todas as variáveis: [docs/config.md](docs/config.md).

## 5. Instalar e ligar

Ainda **sem** liberar o servidor na rede:

```bash
set -a; . ./.env; set +a
./pmo-si install
unset PMO_MIGRATE_DATABASE_URL
./pmo-si serve
```

O sistema atende em http://localhost:8080. Para ligá-lo como serviço do Linux: [docs/setup/aws.md](docs/setup/aws.md), seção 2.

## 6. Primeiro acesso, com a conta root

1. Entre com o usuário `root@pmo-si.invalid` e a senha `root`.
2. O sistema obriga a trocar a senha na hora: no mínimo 14 caracteres, com maiúscula, minúscula, número e caractere especial. Guarde no cofre.
3. **Só depois da troca, libere o servidor na rede.** Antes dela, quem alcançar o servidor entra como root.
4. Em **Administração**, crie um grupo com o papel Administrador e cadastre nele a primeira pessoa. Ela cuida do dia a dia: a root é só para emergência.

Perdeu a senha da root? `./pmo-si break-glass reset` gera uma provisória e mostra uma vez.

## 7. Cadastrar as pessoas

O acesso vem sempre do grupo: a pessoa entra em um grupo, e o grupo tem papéis (Membro, Responsável pelo projeto, Aprovador, Leitor ou Administrador). Quem solicita um projeto não pode aprová-lo.

| Situação da empresa | Como entram |
| --- | --- |
| Com Microsoft Entra ID | Cadastre a pessoa com o Object ID dela. Depois configure, teste e ligue em **Administração > Login da Microsoft** |
| Sem login corporativo | **Administração > Usuários > Novo usuário > Senha do sistema**. A senha provisória vale 3 dias. No primeiro acesso, a pessoa troca a senha e cadastra um aplicativo autenticador |

Com o login da Microsoft ligado, só entram por ele as pessoas cadastradas com Object ID; os usuários com senha do sistema ficam bloqueados. A root continua entrando.

## 8. Operação

| Tarefa | Como |
| --- | --- |
| Saúde | `/health` responde `200`, ou `503` se o banco não responder |
| Atualizar | Backup, parar o serviço, trocar o arquivo, `./pmo-si migrate up` (com `PMO_MIGRATE_DATABASE_URL`) e ligar de novo. **Não rode `install`:** ele volta a senha da root para a inicial |
| Backup e restauração | [docs/setup/instalacao-restauracao.md](docs/setup/instalacao-restauracao.md) |
| Antivírus | [docs/setup/clamav.md](docs/setup/clamav.md) |
| E-mail | [docs/setup/email.md](docs/setup/email.md) |
| AWS | [docs/setup/aws.md](docs/setup/aws.md) |

Não apague `mfa-key` da pasta dos segredos: sem ele, os códigos dos usuários com senha do sistema param de funcionar.

## 9. Antes do uso real

- O login e o e-mail da Microsoft foram testados só com simulação, e a instalação na AWS ainda não foi testada: teste no ambiente da empresa.
- O envio para o Teams e para o SIEM ainda é simulado: nada sai de verdade.
- Lista completa do que cabe a quem implanta: [docs/governance/checklist-g5.md](docs/governance/checklist-g5.md).

## 10. Desenvolver

| Comando | Para quê |
| --- | --- |
| `go build ./...` | Compilar |
| `gofmt -l .` e `go vet ./...` | Formatação e erros comuns |
| `go test ./...` | Testes. Os de integração usam o banco `pmo_si_test`, **que é apagado e recriado** |

As pessoas fictícias existem só nos arquivos de teste (`_test.go`) e não entram no programa. Regras do projeto: [CLAUDE.md](CLAUDE.md).
