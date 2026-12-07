#!/bin/sh
# Creates the wallet's two roles and its two databases, as the README's manual psql steps do.
# Needs WALLET_OWNER_PASSWORD and WALLET_APP_PASSWORD.
(
	set -eu

	: "${WALLET_OWNER_PASSWORD:?WALLET_OWNER_PASSWORD is required}"
	: "${WALLET_APP_PASSWORD:?WALLET_APP_PASSWORD is required}"

	psql -v ON_ERROR_STOP=1 \
		--username "${POSTGRES_USER:-postgres}" \
		--dbname "${POSTGRES_DB:-postgres}" \
		-v owner_password="$WALLET_OWNER_PASSWORD" \
		-v app_password="$WALLET_APP_PASSWORD" <<'SQL'
CREATE ROLE wallet_owner LOGIN PASSWORD :'owner_password';
CREATE ROLE wallet_app LOGIN PASSWORD :'app_password';
CREATE DATABASE wallet OWNER wallet_owner;
CREATE DATABASE wallet_test OWNER wallet_owner;
SQL
)
