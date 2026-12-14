-- Reading texts (14 Dec 2026): one text format for every reading activity
-- (jigsaw, scan race, put it in order, predict and reveal, tap a word). A teacher's own texts
-- (pasted, or written by their own AI assistant through create_reading_text); ready-made texts live in the
-- app's code. Safe to run twice.

create table if not exists public.reading_texts (
  id uuid primary key default gen_random_uuid(),
  owner_id uuid not null references auth.users (id) on delete cascade,
  title text not null check (char_length(title) between 1 and 100),
  level text not null check (level in ('A1', 'A2', 'B1', 'B2', 'C1', 'C2')),
  week integer check (week between 1 and 16),
  parts text[] not null check (
    cardinality(parts) between 2 and 8
    and char_length(array_to_string(parts, '')) <= 12000
  ),
  questions jsonb not null default '[]'::jsonb check (
    jsonb_typeof(questions) = 'array' and jsonb_array_length(questions) <= 10
  ),
  words jsonb not null default '[]'::jsonb check (
    jsonb_typeof(words) = 'array' and jsonb_array_length(words) <= 30
  ),
  finds jsonb not null default '[]'::jsonb check (
    jsonb_typeof(finds) = 'array' and jsonb_array_length(finds) <= 12
  ),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index if not exists reading_texts_owner on public.reading_texts (owner_id, created_at desc);

alter table public.reading_texts enable row level security;

drop policy if exists "Teachers manage their own reading texts" on public.reading_texts;
create policy "Teachers manage their own reading texts"
  on public.reading_texts for all to authenticated
  using (owner_id = auth.uid())
  with check (owner_id = auth.uid() and public.is_teacher());

-- (The classroom app adds a policy here so students of a session that reads a text can read it too; that
-- needs the app's own session tables, so it is not part of this server's schema. Same version number as
-- the app's migration, so a shared database records it once.)

drop trigger if exists reading_texts_touch on public.reading_texts;
create trigger reading_texts_touch before update on public.reading_texts
  for each row execute function public.touch_updated_at();
