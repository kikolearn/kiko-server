#!/bin/sh
# Runs once, when the database volume is first made (Postgres' /docker-entrypoint-initdb.d).
# Makes the roles that Supabase Auth (GoTrue) and PostgREST expect, like a Supabase project has.
set -eu
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<SQL
-- Who PostgREST becomes for a request: anon (no sign-in) or authenticated (a signed-in teacher).
create role anon nologin noinherit;
create role authenticated nologin noinherit;
create role service_role nologin noinherit bypassrls;
-- PostgREST logs in as authenticator and switches to one of the roles above.
create role authenticator login noinherit password '${AUTHENTICATOR_PASSWORD}';
grant anon, authenticated, service_role to authenticator;
-- Supabase Auth keeps its tables in the auth schema, which it owns.
create role supabase_auth_admin login createrole noinherit password '${AUTH_ADMIN_PASSWORD}';
create schema auth authorization supabase_auth_admin;
grant usage on schema auth to anon, authenticated, service_role;
alter role supabase_auth_admin set search_path = auth;
grant usage on schema public to anon, authenticated, service_role;
alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
alter default privileges in schema public grant all on sequences to anon, authenticated, service_role;
alter default privileges in schema public grant all on functions to anon, authenticated, service_role;
SQL
