#!/bin/sh
# Fills the empty secrets in .env with long random values (run it once, after copying
# .env.example to .env). Values you have already set are left alone.
set -eu
cd "$(dirname "$0")/.."
[ -f .env ] || cp .env.example .env
random() { head -c 48 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c "$1"; }
for name in POSTGRES_PASSWORD AUTHENTICATOR_PASSWORD AUTH_ADMIN_PASSWORD JWT_SECRET PUBLISHABLE_KEY; do
  if grep -q "^$name=$" .env; then
    case $name in
      PUBLISHABLE_KEY) value="kiko_publishable_$(random 24)" ;;
      *) value=$(random 40) ;;
    esac
    sed "s|^$name=$|$name=$value|" .env > .env.tmp && mv .env.tmp .env
    echo "set $name"
  fi
done
echo "done: your secrets are in .env (keep that file private)"
