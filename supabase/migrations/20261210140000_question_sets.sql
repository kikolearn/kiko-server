-- Kiko server: question sets (10 Dec 2026).
--
-- A question set is a teacher's own list of conversation questions (for speaking activities:
-- pairs, groups, a question on the board), each with up to 3 follow-up questions. Sets belong to
-- the teacher who made them and are private unless shared:
--   private  only the owner sees it
--   link     anyone with its share code can see it and copy it into their own sets (the copy
--            names the original); the owner's set itself never changes hands
--   public   listed for everyone ("picks"); only an admin can make a set public
-- A copy is the copier's own private set: changing it never changes the original.
--
-- Teachers change their own sets straight through PostgREST (RLS decides); reading a shared set
-- by its code and copying it go through the two functions at the end.
-- Safe to run twice.

-- ===========================================================================
-- Settings (change them here; the server's tools use the same numbers)
-- ===========================================================================
-- Most questions in one set: 200 (kiko_check_question_count).
-- Follow-ups per question: 3. Lengths: name 80, purpose 200, question 300, follow-up 200.

-- ===========================================================================
-- Tables
-- ===========================================================================

-- kiko_short_texts: every text in the list is 1 to max characters (for check constraints).
create or replace function public.kiko_short_texts(p_list text[], p_max integer) returns boolean
language sql immutable set search_path = '' as $$
  select coalesce(bool_and(char_length(btrim(t)) between 1 and p_max), true) from unnest(p_list) t;
$$;

create table if not exists public.question_sets (
  id uuid primary key default gen_random_uuid(),
  owner_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  organization_id uuid references public.organizations (id) on delete set null,
  name text not null check (char_length(btrim(name)) between 1 and 80),
  -- One line on what the set is for ("First lesson with a new group").
  purpose text not null default '' check (char_length(purpose) <= 200),
  -- CEFR levels it suits; empty = any level (sets are for any audience, not only schools).
  levels text[] not null default '{}' check (levels <@ array['A1', 'A2', 'B1', 'B2', 'C1', 'C2']),
  -- The language of the questions (ISO code: en, it, es ...).
  language text not null default 'en' check (language ~ '^[a-z]{2,3}(-[A-Za-z]{2,4})?$'),
  sharing text not null default 'private' check (sharing in ('private', 'link', 'public')),
  -- Given when the set is first shared (link or public); kept if it goes private again, so
  -- sharing it again gives the same link.
  share_code text unique check (share_code ~ '^[A-Z2-9]{8}$'),
  -- A copy names its original (the original may be deleted later: the names stay).
  copied_from uuid references public.question_sets (id) on delete set null,
  copied_from_name text,
  copied_from_owner text,
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index if not exists question_sets_owner_idx on public.question_sets (owner_id, created_at);
create index if not exists question_sets_public_idx on public.question_sets (sharing) where sharing = 'public';

create table if not exists public.set_questions (
  id uuid primary key default gen_random_uuid(),
  set_id uuid not null references public.question_sets (id) on delete cascade,
  text text not null check (char_length(btrim(text)) between 1 and 300),
  -- Up to 3 follow-up questions; none = the activity's general follow-ups.
  follow_ups text[] not null default '{}'
    check (cardinality(follow_ups) <= 3 and public.kiko_short_texts(follow_ups, 200)),
  -- Optional: the level this one question suits (a mixed set); null = the set's levels.
  level text check (level in ('A1', 'A2', 'B1', 'B2', 'C1', 'C2')),
  position integer not null default 0,
  active boolean not null default true,
  created_at timestamptz not null default now()
);
create index if not exists set_questions_set_idx on public.set_questions (set_id, position);

-- ===========================================================================
-- Rules kept by triggers
-- ===========================================================================

create or replace function public.kiko_new_share_code() returns text
language plpgsql volatile set search_path = '' as $$
declare
  v_code text;
begin
  loop
    select string_agg(substr('ABCDEFGHJKLMNPQRSTUVWXYZ23456789', 1 + floor(random() * 32)::integer, 1), '')
      into v_code from generate_series(1, 8);
    exit when not exists (select 1 from public.question_sets where share_code = v_code);
  end loop;
  return v_code;
end;
$$;

-- Before a set is saved: the owner can't be changed, only an admin makes a set public, a shared
-- set gets a share code, and the teacher's organization is filled in.
create or replace function public.kiko_question_set_rules() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  if tg_op = 'UPDATE' then
    new.owner_id := old.owner_id;
    new.created_at := old.created_at;
  elsif new.organization_id is null then
    select t.organization_id into new.organization_id from public.teachers t where t.user_id = new.owner_id;
  end if;
  if new.sharing = 'public' and (tg_op = 'INSERT' or old.sharing <> 'public')
     and auth.uid() is not null and not public.is_admin() then
    raise exception using errcode = 'PT403', detail = 'not_allowed',
      message = 'Only an admin can make a set public. Share it with a link instead.';
  end if;
  if new.sharing <> 'private' and new.share_code is null then
    new.share_code := public.kiko_new_share_code();
  end if;
  new.name := btrim(new.name);
  new.updated_at := now();
  return new;
end;
$$;
drop trigger if exists question_sets_rules on public.question_sets;
create trigger question_sets_rules before insert or update on public.question_sets
  for each row execute function public.kiko_question_set_rules();

-- At most 200 questions in a set (checked after each statement, so a pasted list is one check).
create or replace function public.kiko_check_question_count() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  if exists (select 1 from public.set_questions q where q.set_id in (select set_id from new_rows)
             group by q.set_id having count(*) > 200) then
    raise exception using errcode = 'PT422', detail = 'too_many_items', message = 'A set can have at most 200 questions.';
  end if;
  return null;
end;
$$;
drop trigger if exists set_questions_count on public.set_questions;
create trigger set_questions_count after insert on public.set_questions
  referencing new table as new_rows for each statement execute function public.kiko_check_question_count();

-- ===========================================================================
-- Row-level security
-- ===========================================================================

-- Helpers (security definer, so a policy on one table can look at the other without looping).
create or replace function public.kiko_owns_question_set(p_set_id uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.question_sets s where s.id = p_set_id and s.owner_id = auth.uid());
$$;
create or replace function public.kiko_question_set_is_public(p_set_id uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.question_sets s where s.id = p_set_id and s.sharing = 'public' and s.active);
$$;

alter table public.question_sets enable row level security;
alter table public.set_questions enable row level security;

drop policy if exists "Question sets: own and public" on public.question_sets;
create policy "Question sets: own and public" on public.question_sets for select to anon, authenticated
  using (owner_id = (select auth.uid()) or (sharing = 'public' and active));
drop policy if exists "Question sets: teachers add their own" on public.question_sets;
create policy "Question sets: teachers add their own" on public.question_sets for insert to authenticated
  with check (owner_id = (select auth.uid()) and (select public.is_teacher()));
drop policy if exists "Question sets: change own" on public.question_sets;
create policy "Question sets: change own" on public.question_sets for update to authenticated
  using (owner_id = (select auth.uid())) with check (owner_id = (select auth.uid()));
drop policy if exists "Question sets: delete own" on public.question_sets;
create policy "Question sets: delete own" on public.question_sets for delete to authenticated
  using (owner_id = (select auth.uid()));

drop policy if exists "Set questions: own and public sets" on public.set_questions;
create policy "Set questions: own and public sets" on public.set_questions for select to anon, authenticated
  using (public.kiko_owns_question_set(set_id) or (active and public.kiko_question_set_is_public(set_id)));
drop policy if exists "Set questions: add to own sets" on public.set_questions;
create policy "Set questions: add to own sets" on public.set_questions for insert to authenticated
  with check (public.kiko_owns_question_set(set_id));
drop policy if exists "Set questions: change in own sets" on public.set_questions;
create policy "Set questions: change in own sets" on public.set_questions for update to authenticated
  using (public.kiko_owns_question_set(set_id)) with check (public.kiko_owns_question_set(set_id));
drop policy if exists "Set questions: delete from own sets" on public.set_questions;
create policy "Set questions: delete from own sets" on public.set_questions for delete to authenticated
  using (public.kiko_owns_question_set(set_id));

revoke all on public.question_sets, public.set_questions from anon;
grant select on public.question_sets, public.set_questions to anon;
grant select, insert, update, delete on public.question_sets, public.set_questions to authenticated;

-- ===========================================================================
-- Shared sets: read one by its code, copy it
-- ===========================================================================

-- question_set_by_code: a shared (link or public) set and its active questions, by share code.
-- Anyone may call it (a share link can be opened before signing in). Null when there is no such
-- shared set.
create or replace function public.question_set_by_code(p_code text) returns jsonb
language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'id', s.id, 'name', s.name, 'purpose', s.purpose, 'levels', to_jsonb(s.levels), 'language', s.language,
    'sharing', s.sharing, 'share_code', s.share_code,
    'owner_name', (select t.display_name from public.teachers t where t.user_id = s.owner_id),
    'copied_from_name', s.copied_from_name, 'copied_from_owner', s.copied_from_owner,
    'questions', coalesce((
      select jsonb_agg(jsonb_build_object('text', q.text, 'follow_ups', to_jsonb(q.follow_ups), 'level', q.level)
                       order by q.position, q.created_at)
      from public.set_questions q where q.set_id = s.id and q.active), '[]'::jsonb))
  from public.question_sets s
  where s.share_code = upper(btrim(p_code)) and s.sharing <> 'private' and s.active;
$$;
revoke all on function public.question_set_by_code(text) from public;
grant execute on function public.question_set_by_code(text) to anon, authenticated;

-- kiko_copy_question_set: copies a shared set (by its share code) into the caller's own sets, as a
-- private set that names the original. Teachers only. Returns the new set's id.
create or replace function public.kiko_copy_question_set(p_code text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_from public.question_sets;
  v_new uuid;
begin
  if v_uid is null or not public.is_teacher() then
    raise exception using errcode = 'PT403', detail = 'teachers_only', message = 'Only teachers can copy question sets.';
  end if;
  select * into v_from from public.question_sets s
  where s.share_code = upper(btrim(p_code)) and s.sharing <> 'private' and s.active;
  if not found then
    raise exception using errcode = 'PT404', detail = 'not_found', message = 'There is no shared question set with that code.';
  end if;
  insert into public.question_sets (owner_id, name, purpose, levels, language, copied_from, copied_from_name, copied_from_owner)
  values (v_uid, v_from.name, v_from.purpose, v_from.levels, v_from.language, v_from.id, v_from.name,
          (select t.display_name from public.teachers t where t.user_id = v_from.owner_id))
  returning id into v_new;
  insert into public.set_questions (set_id, text, follow_ups, level, position)
  select v_new, q.text, q.follow_ups, q.level, row_number() over (order by q.position, q.created_at)
  from public.set_questions q where q.set_id = v_from.id and q.active;
  return v_new;
end;
$$;
revoke all on function public.kiko_copy_question_set(text) from public, anon;
grant execute on function public.kiko_copy_question_set(text) to authenticated;

-- ===========================================================================
-- Saves that write several rows: the daily change limit, the set and its questions in one
-- transaction (the server's create_question_set and add_questions), so never half a set.
-- They run as the teacher, so the RLS rules above still decide.
-- ===========================================================================

create or replace function public.kiko_create_question_set(p_set jsonb, p_questions jsonb, p_tool text, p_daily_limit integer)
returns uuid language plpgsql set search_path = '' as $$
declare
  v_id uuid;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  insert into public.question_sets (name, purpose, levels, language)
  select s.name, coalesce(s.purpose, ''), coalesce(s.levels, '{}'), coalesce(s.language, 'en')
  from jsonb_populate_record(null::public.question_sets, p_set) s
  returning id into v_id;
  insert into public.set_questions (set_id, text, follow_ups, level, position)
  select v_id, q.text, coalesce(q.follow_ups, '{}'), q.level, e.n
  from jsonb_array_elements(p_questions) with ordinality e(item, n),
       jsonb_populate_record(null::public.set_questions, e.item) q;
  return v_id;
end;
$$;

create or replace function public.kiko_add_set_questions(p_set_id uuid, p_questions jsonb, p_tool text, p_daily_limit integer)
returns void language plpgsql set search_path = '' as $$
declare
  v_last integer;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  perform 1 from public.question_sets s where s.id = p_set_id and s.owner_id = (select auth.uid()) for update;
  if not found then
    raise exception using errcode = 'PT404', detail = 'not_found', message = 'I couldn''t find that question set in your account.';
  end if;
  select coalesce(max(q.position), 0) into v_last from public.set_questions q where q.set_id = p_set_id;
  insert into public.set_questions (set_id, text, follow_ups, level, position)
  select p_set_id, q.text, coalesce(q.follow_ups, '{}'), q.level, v_last + e.n
  from jsonb_array_elements(p_questions) with ordinality e(item, n),
       jsonb_populate_record(null::public.set_questions, e.item) q;
end;
$$;

revoke all on function public.kiko_create_question_set(jsonb, jsonb, text, integer),
  public.kiko_add_set_questions(uuid, jsonb, text, integer) from public, anon;
grant execute on function public.kiko_create_question_set(jsonb, jsonb, text, integer),
  public.kiko_add_set_questions(uuid, jsonb, text, integer) to authenticated;

revoke all on function public.kiko_new_share_code() from public, anon, authenticated;
revoke all on function public.kiko_owns_question_set(uuid), public.kiko_question_set_is_public(uuid) from public;
grant execute on function public.kiko_owns_question_set(uuid), public.kiko_question_set_is_public(uuid) to anon, authenticated;
