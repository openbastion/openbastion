#!/bin/sh
# The preview's database target (deploy/base44/docker-compose.yml, ADR-0237): a real PostgreSQL that
# takes TLS connections only, with a small shop to read. Development values: a real target has its own.
set -eu

if [ ! -s /key/key.pem ] || [ ! -s /trust/cert.pem ]; then
  # The private key stays in this container's volume; the proxy and the seed read only the certificate.
  umask 077
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 \
    -keyout /key/key.pem -out /key/cert.pem -subj /CN=database-target \
    -addext subjectAltName=DNS:database-target 2>/dev/null
  chown -R postgres /key
  umask 022
  cp /key/cert.pem /trust/cert.pem
fi

mkdir -p /docker-entrypoint-initdb.d
cat >/docker-entrypoint-initdb.d/10-shop.sh <<'INIT'
set -eu
psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres <<'SQL'
\getenv app_password APP_PASSWORD
CREATE ROLE shop_app LOGIN PASSWORD :'app_password';
CREATE DATABASE shop;
\connect shop
CREATE TABLE customers (id int PRIMARY KEY, name text NOT NULL, city text);
CREATE TABLE orders (id int PRIMARY KEY, customer_id int NOT NULL REFERENCES customers, amount numeric(10,2) NOT NULL, placed_at timestamptz NOT NULL);
CREATE INDEX orders_customer ON orders (customer_id);
INSERT INTO customers VALUES (1, 'Awa Koné', 'Abidjan'), (2, 'Louis Martin', 'Lyon'), (3, 'Mei Tanaka', NULL);
INSERT INTO orders SELECT n, 1 + n % 3, n * 7.5, timestamptz '2026-01-01' + n * interval '1 hour' FROM generate_series(1, 2500) AS n;
GRANT SELECT, INSERT, UPDATE, DELETE ON customers, orders TO shop_app;
SQL
printf 'local all all trust\nhostssl all all all scram-sha-256\n' >"$PGDATA/pg_hba.conf"
INIT

exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/key/cert.pem -c ssl_key_file=/key/key.pem
