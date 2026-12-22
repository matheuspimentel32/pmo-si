# Preparação do PostgreSQL local (você roda, com sudo)

Fonte: plano G3, seção 6 (aprovado em 2026-12-20). O assistente não roda `sudo` nem define senhas.

## 1. TLS com CA local

```bash
mkdir -p ~/.config/pmo-si && cd "$(mktemp -d)"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out root.crt -days 365 -subj "/CN=pmo-si-local-ca"
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout server.key -out server.csr -subj "/CN=localhost"
printf "subjectAltName=DNS:localhost,IP:127.0.0.1,IP:::1\n" > san.ext
openssl x509 -req -in server.csr -CA root.crt -CAkey ca.key -CAcreateserial -out server.crt -days 365 -extfile san.ext
shred -u ca.key                       # chave da CA apagada depois de assinar (G3-S7)
cp root.crt ~/.config/pmo-si/root.crt
sudo install -d -o postgres -g postgres -m 700 /etc/postgresql/18/main/pmo-tls
sudo install -o postgres -g postgres -m 600 server.key server.crt /etc/postgresql/18/main/pmo-tls/
shred -u server.key
```

Em `/etc/postgresql/18/main/postgresql.conf`:

```
ssl = on
ssl_cert_file = '/etc/postgresql/18/main/pmo-tls/server.crt'
ssl_key_file  = '/etc/postgresql/18/main/pmo-tls/server.key'
ssl_min_protocol_version = 'TLSv1.3'
password_encryption = 'scram-sha-256'
```

## 2. pg_hba.conf (no topo do arquivo)

```
local     pmo_si,pmo_si_test  pmo_app,pmo_migrator                reject
hostssl   pmo_si,pmo_si_test  pmo_app,pmo_migrator  127.0.0.1/32  scram-sha-256
hostssl   pmo_si,pmo_si_test  pmo_app,pmo_migrator  ::1/128       scram-sha-256
hostnossl pmo_si,pmo_si_test  all                   0.0.0.0/0     reject
hostnossl pmo_si,pmo_si_test  all                   ::/0          reject
```

Depois: `sudo systemctl restart postgresql` (ou `sudo pg_ctlcluster 18 main restart`).

## 3. Usuários, bancos e schema (`sudo -u postgres psql`)

```sql
CREATE ROLE pmo_migrator LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
CREATE ROLE pmo_app      LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE CONNECTION LIMIT 20;
\password pmo_migrator
\password pmo_app
CREATE DATABASE pmo_si      OWNER pmo_migrator;
CREATE DATABASE pmo_si_test OWNER pmo_migrator;
ALTER ROLE pmo_app      SET search_path = pmo;
ALTER ROLE pmo_migrator SET search_path = pmo;
```

Em cada banco (`\c pmo_si`, depois `\c pmo_si_test`), trocando `<banco>`:

```sql
REVOKE ALL ON DATABASE <banco> FROM PUBLIC;
GRANT CONNECT ON DATABASE <banco> TO pmo_app;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA pmo AUTHORIZATION pmo_migrator;
GRANT USAGE ON SCHEMA pmo TO pmo_app;
```

## 4. Primeira subida

Crie o `.env` conforme `docs/config.md` (com `PMO_SECRETS_DIR`) e a pasta `mkdir -p -m 700 ~/.config/pmo-si/secrets`. Depois rode (senha inicial do root e restauração: `instalacao-restauracao.md`):

```bash
set -a; . ./.env; set +a
go run ./cmd/pmo-si install
go run ./cmd/pmo-si seed
go run ./cmd/pmo-si serve      # abra http://localhost:8080
```
