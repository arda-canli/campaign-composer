#!/bin/sh
# Creates one database and one login role per owner (D-008): campaign, crm and
# messaging. Each role owns only its own database, and PUBLIC may not connect
# to any of them, so a service holding one password cannot read another
# service's data even though they share a server.
#
# This is a shell script rather than a plain .sql file because the role
# passwords come from environment variables, which SQL files in
# docker-entrypoint-initdb.d cannot read. The official image runs this once,
# on first start of an empty data directory, as the postgres superuser.
#
# It is also safe to run again by hand: every step checks before it creates.
set -eu

: "${POSTGRES_USER:=postgres}"
: "${CAMPAIGN_DB_PASSWORD:?CAMPAIGN_DB_PASSWORD must be set}"
: "${CRM_DB_PASSWORD:?CRM_DB_PASSWORD must be set}"
: "${MESSAGING_DB_PASSWORD:?MESSAGING_DB_PASSWORD must be set}"

# provision <database> <role> <name of the environment variable with the password>
provision() {
	# The password is read inside psql with \getenv, so it never appears on a
	# command line (visible in `ps`). CREATE ROLE and CREATE DATABASE have no
	# IF NOT EXISTS, so \gexec runs the generated statement only when needed.
	psql -v ON_ERROR_STOP=1 -v db="$1" -v role="$2" -v pwvar="$3" \
		--username "$POSTGRES_USER" --dbname postgres <<'SQL'
\getenv pw :pwvar
SELECT format('CREATE ROLE %I LOGIN', :'role')
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = :'role') \gexec
SELECT format('ALTER ROLE %I PASSWORD %L', :'role', :'pw') \gexec
SELECT format('CREATE DATABASE %I OWNER %I', :'db', :'role')
  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = :'db') \gexec
SELECT format('REVOKE CONNECT ON DATABASE %I FROM PUBLIC', :'db') \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'db', :'role') \gexec
SQL
}

provision campaign  campaign_app  CAMPAIGN_DB_PASSWORD
provision crm       crm_app       CRM_DB_PASSWORD
provision messaging messaging_app MESSAGING_DB_PASSWORD
