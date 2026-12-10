#!/bin/sh
# Applies every file in supabase/migrations, oldest first. Each file is safe to run again, so this
# simply runs them all whenever the stack starts (no table of applied migrations needed).
set -eu
for f in /migrations/*.sql; do
  echo "applying $(basename "$f")"
  psql -v ON_ERROR_STOP=1 -q -f "$f"
done
# Tell PostgREST to read the (maybe new) tables and functions.
psql -q -c "notify pgrst, 'reload schema'"
echo "database ready"
