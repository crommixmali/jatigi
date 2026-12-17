-- One-time setup for pgstore's integration tests. Run as a PostgreSQL
-- superuser, for example:  psql -U postgres -f pgstore/scripts/test-db.sql
--
-- jatigi_owner owns the schema (runs migrations). jatigi_app is a plain role
-- with no SUPERUSER and no BYPASSRLS, as the application should be in
-- production. Test-only passwords; never reuse them.

CREATE ROLE jatigi_owner LOGIN PASSWORD 'owner';
CREATE ROLE jatigi_app   LOGIN PASSWORD 'app';
CREATE DATABASE jatigi_test OWNER jatigi_owner;
