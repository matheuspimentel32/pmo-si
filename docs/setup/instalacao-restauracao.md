# Instalação, primeiro acesso e restauração (F5.2)

Variáveis de ambiente em `docs/config.md`. O `install` usa `PMO_ENV`, `PMO_DATABASE_URL`, `PMO_MIGRATE_DATABASE_URL` e `PMO_SECRETS_DIR`.

## 1. Instalação e primeiro acesso

1. Prepare o PostgreSQL (`docs/setup/postgres-local.md`) e a pasta: `mkdir -p -m 700 ~/.config/pmo-si/secrets`.
2. Com o servidor **parado** e **sem acesso pela rede**, rode `pmo-si install`. Ele aplica as migrações, dá ao root a senha inicial, encerra as sessões de todos e grava o identificador da instalação no banco e em `PMO_SECRETS_DIR/installation-id`.
3. Para aceitar arquivos de evidência, instale o antivírus (`docs/setup/clamav.md`) e defina `PMO_CLAMAV_ADDR`. Suba o servidor (`pmo-si serve`) e entre com `root@pmo-si.invalid`, senha inicial **`root`**.
4. O sistema só deixa trocar a senha ou sair. Escolha a senha nova (14 caracteres ou mais, com maiúscula, minúscula, número e especial) e guarde num cofre.
5. **Só então libere o servidor na rede.** Até a troca, qualquer pessoa que alcance o servidor entra como root (risco aceito no G1).

Atualizando de uma versão anterior à 5.2: o `serve` recusa subir até o primeiro `install`. A senha atual do root deixa de valer.

## 2. Backup

O arquivo contém dados pessoais, hashes de senha e os segredos do MFA dos usuários locais, cifrados com uma chave que não está nele: proteja como o próprio banco.

```bash
export PGSSLMODE=verify-full PGSSLROOTCERT=~/.config/pmo-si/root.crt
umask 077
pg_dump -h localhost -U pmo_migrator -d pmo_si -Fc -n pmo -f pmo_si.dump
```

A pasta `PMO_SECRETS_DIR` fica **fora** do backup do banco e não deve ser copiada para outro servidor: é ela que permite reconhecer um banco que veio de fora.

## 3. Restauração

1. **Pare o servidor** e tire o acesso pela rede.
2. Em servidor novo, prepare o PostgreSQL e a pasta como na seção 1.
3. Remova o schema atual e restaure. **O primeiro comando apaga os dados atuais do banco**; se eles ainda importam, faça antes um backup deles. Não use `--no-privileges`: as permissões do `pmo_app` vêm do backup.

```bash
psql -h localhost -U pmo_migrator -d pmo_si -c 'DROP SCHEMA pmo CASCADE'
pg_restore -h localhost -U pmo_migrator -d pmo_si --no-owner --exit-on-error --single-transaction pmo_si.dump
```

4. **Rode `pmo-si install`, sempre.** Em outro servidor, o `serve` recusa subir sem isso. No **mesmo** servidor, o sistema pode não perceber a restauração, e as sessões e a senha antigas do backup voltariam a valer.
5. Faça o primeiro acesso e troque a senha (seção 1, passos 3 a 5).
6. Em servidor novo, cole de novo o client secret em **Administração > Login da Microsoft**.
7. Em servidor novo, se houver usuários locais (F9), a chave do MFA é outra e os códigos antigos não funcionam. Entre com a root e use **Redefinir acesso** no cadastro de cada um.
