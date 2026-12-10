-- Kiko server: the starter schema.
--
-- What the MCP server and web API need: teachers, classes, grammar quiz sets, GPS tours, marked
-- writing and the usage counts behind the daily limits. Every table has row-level security
-- (RLS): the server always acts AS the signed-in teacher (their own Supabase token), so these
-- rules decide what each teacher can see and change. Nothing here uses the service-role key.
--
-- Works on Supabase (hosted or `supabase start`) and on the docker-compose stack in deploy/,
-- which runs Supabase's own sign-in server (GoTrue) and PostgREST on a plain Postgres.
-- Safe to run twice.

-- ===========================================================================
-- Teachers
-- ===========================================================================

-- Optional grouping of teachers (a school, a department). Only a label for now.
create table if not exists public.organizations (
  id uuid primary key default gen_random_uuid(),
  name text not null unique check (char_length(name) between 1 and 80),
  created_at timestamptz not null default now()
);

-- Who may use the teacher tools. A signed-in user without a row here is a student/player.
--   admin          sees every teacher and every teacher's usage
--   teacher        normal limits
--   guest_teacher  low limits (see limits.go)
--   student        a switched-off teacher account (kept so it isn't remade)
create table if not exists public.teachers (
  user_id uuid primary key references auth.users (id) on delete cascade,
  username text not null unique check (username ~ '^[a-z0-9._-]{3,30}$'),
  display_name text not null check (char_length(display_name) between 1 and 80),
  email text unique check (email is null or email = lower(email)),
  role text not null default 'teacher' check (role in ('admin', 'teacher', 'guest_teacher', 'student')),
  organization_id uuid references public.organizations (id) on delete set null,
  created_at timestamptz not null default now()
);

-- Server-wide settings, one row. Change them with SQL (as the database owner).
create table if not exists public.server_settings (
  id boolean primary key default true check (id),
  -- May anyone who signs up become a teacher? (The very first account always becomes admin.)
  open_teacher_signup boolean not null default true,
  -- The role a new teacher gets: 'teacher' or 'guest_teacher' (low limits).
  new_teacher_role text not null default 'teacher' check (new_teacher_role in ('teacher', 'guest_teacher'))
);
insert into public.server_settings (id) values (true) on conflict do nothing;

create or replace function public.is_teacher() returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from public.teachers where user_id = auth.uid() and role in ('admin', 'teacher', 'guest_teacher')
  );
$$;

create or replace function public.is_admin() returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.teachers where user_id = auth.uid() and role = 'admin');
$$;

-- kiko_become_teacher: the signed-in user asks for a teacher row (the web pages call it after
-- sign-up). The first teacher ever becomes admin; after that it depends on server_settings.
-- Returns the role they have now ('student' when sign-up is closed).
create or replace function public.kiko_become_teacher(p_display_name text) returns text
language plpgsql security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_email text;
  v_role text;
  v_settings public.server_settings;
  v_base text;
  v_username text;
  v_n integer := 1;
begin
  if v_uid is null then
    raise exception using errcode = 'PT401', message = 'Please sign in first.', detail = 'not_signed_in';
  end if;
  select role into v_role from public.teachers where user_id = v_uid;
  if found then
    return v_role;
  end if;
  select lower(u.email) into v_email from auth.users u where u.id = v_uid;
  if v_email is null then
    raise exception using errcode = 'PT403', message = 'Teacher accounts need an email address.', detail = 'teachers_only';
  end if;
  perform pg_advisory_xact_lock(hashtextextended('kiko_become_teacher', 0));
  select * into v_settings from public.server_settings where id;
  if not exists (select 1 from public.teachers) then
    v_role := 'admin';
  elsif coalesce(v_settings.open_teacher_signup, false) then
    v_role := coalesce(v_settings.new_teacher_role, 'guest_teacher');
  else
    return 'student';
  end if;
  v_base := left(regexp_replace(split_part(v_email, '@', 1), '[^a-z0-9._-]', '', 'g'), 24);
  if char_length(v_base) < 3 then
    v_base := 'teacher';
  end if;
  v_username := v_base;
  while exists (select 1 from public.teachers where username = v_username) loop
    v_n := v_n + 1;
    v_username := v_base || v_n;
  end loop;
  insert into public.teachers (user_id, username, display_name, email, role)
  values (v_uid, v_username, coalesce(nullif(left(trim(p_display_name), 80), ''), v_username), v_email, v_role);
  return v_role;
end;
$$;

-- ===========================================================================
-- Classes (optional: quiz sets, tours and marked writing can belong to one)
-- ===========================================================================

create table if not exists public.classes (
  id uuid primary key default gen_random_uuid(),
  created_by uuid not null default auth.uid() references auth.users (id) on delete cascade,
  created_at timestamptz not null default now(),
  name text not null check (char_length(name) between 1 and 40),
  -- The level the class is working towards; "+" = clearly above a level, not yet the next.
  target_level text not null check (target_level in ('A1', 'A1+', 'A2', 'A2+', 'B1', 'B1+', 'B2', 'B2+', 'C1', 'C2')),
  -- 'ielts' classes keep a band (0-9) as their target; saving IELTS marking isn't supported yet.
  course text not null default 'general' check (course in ('general', 'ielts')),
  target_band numeric(2, 1) check (target_band between 0 and 9)
);
create unique index if not exists classes_name_idx on public.classes (created_by, lower(name));

create table if not exists public.class_students (
  id uuid primary key default gen_random_uuid(),
  created_by uuid not null default auth.uid() references auth.users (id) on delete cascade,
  class_id uuid not null references public.classes (id) on delete cascade,
  created_at timestamptz not null default now(),
  name text not null check (char_length(name) between 1 and 80),
  student_key text not null,
  unique (class_id, student_key)
);

-- ===========================================================================
-- Marked writing: a CLASS SET is one piece of writing from a whole class; each student's text
-- and its feedback is a PAGE.
-- ===========================================================================

create table if not exists public.class_sets (
  id uuid primary key default gen_random_uuid(),
  created_by uuid not null default auth.uid() references auth.users (id) on delete cascade,
  created_at timestamptz not null default now(),
  class_id uuid references public.classes (id) on delete set null,
  course text not null default 'general' check (course in ('general', 'ielts')),
  title text not null default '',
  class_name text not null default '',
  level text not null check (level in ('A1', 'A2', 'B1', 'B2', 'C1', 'C2')),
  task text not null default '',
  grammar_focus text not null default '',
  file_name text not null default '',
  page_count integer not null default 0
);
create index if not exists class_sets_created_by_idx on public.class_sets (created_by, created_at desc);
create index if not exists class_sets_class_idx on public.class_sets (class_id, created_at desc);

create table if not exists public.class_set_pages (
  id uuid primary key default gen_random_uuid(),
  set_id uuid not null references public.class_sets (id) on delete cascade,
  created_by uuid not null default auth.uid() references auth.users (id) on delete cascade,
  page_number integer not null,
  student_name text not null default '',
  student_key text not null default '',
  student_id uuid references public.class_students (id) on delete set null,
  photo_path text not null default '',
  status text not null default 'waiting' check (status in ('waiting', 'reading', 'marking', 'done', 'error')),
  error text,
  transcript text,
  sheet jsonb,
  feedback jsonb,
  cefr_level text,
  area_levels jsonb,
  continues_page integer, -- a later page of the same student's writing (it has no feedback)
  edited_text text,
  reading_checked boolean not null default false,
  band numeric(2, 1) check (band between 0 and 9),
  -- 'school_marker' = mark_essay's feedback, unchanged; 'assistant' = the teacher's own assistant marked it.
  marked_by text default 'school_marker' check (marked_by in ('school_marker', 'assistant')),
  updated_at timestamptz not null default now(),
  unique (set_id, page_number)
);
create index if not exists class_set_pages_student_idx on public.class_set_pages (created_by, student_key);
create index if not exists class_set_pages_student_id_idx on public.class_set_pages (student_id);

-- ===========================================================================
-- Grammar quizzes: a SET (e.g. one week) holds QUIZZES 1..n, each a list of QUESTIONS.
-- ===========================================================================

create table if not exists public.quiz_sets (
  id uuid primary key default gen_random_uuid(),
  host_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  name text not null check (char_length(name) between 1 and 80),
  levels text[] not null,
  grammar jsonb not null default '{}', -- the grammar taught, per level: {"A2": "past simple"}
  quiz_count integer not null check (quiz_count between 1 and 10),
  remakes integer not null default 0,
  class_id uuid references public.classes (id) on delete set null,
  created_at timestamptz not null default now()
);
create index if not exists quiz_sets_host_idx on public.quiz_sets (host_id, created_at desc);

create table if not exists public.quiz_questions (
  id uuid primary key default gen_random_uuid(),
  set_id uuid not null references public.quiz_sets (id) on delete cascade,
  quiz integer not null,
  position integer not null,
  level text not null,
  kind text not null check (kind in ('choose', 'right-wrong', 'find-mistake')),
  prompt text not null check (char_length(prompt) between 1 and 300),
  options text[] not null check (cardinality(options) between 2 and 4),
  answer integer not null check (answer >= 0 and answer < 4),
  why text not null default '',
  created_at timestamptz not null default now()
);
create index if not exists quiz_questions_set_idx on public.quiz_questions (set_id, quiz, position);

-- ===========================================================================
-- GPS tours: stops (places) with tasks. `stops` is a JSON list:
--   [{id, name, area, at: {lat, lng}, radiusM, clue, backupCode?, tasks: [{id, kind, prompt, wordTarget?}]}]
-- ===========================================================================

create table if not exists public.tours (
  id uuid primary key default gen_random_uuid(),
  host_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  class_id uuid references public.classes (id) on delete set null,
  title text not null check (char_length(title) between 1 and 80),
  description text not null default '' check (char_length(description) <= 300),
  level text not null check (level in ('A1', 'A2', 'B1', 'B2', 'C1', 'C2')),
  meeting_point jsonb not null,
  aim integer not null check (aim between 1 and 30), -- how many stops a group should visit
  stops jsonb not null default '[]' check (jsonb_typeof(stops) = 'array'),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index if not exists tours_host_idx on public.tours (host_id, created_at desc);

create or replace function public.touch_updated_at() returns trigger
language plpgsql set search_path = '' as $$
begin
  new.updated_at := now();
  return new;
end;
$$;
drop trigger if exists tours_touch on public.tours;
create trigger tours_touch before update on public.tours for each row execute function public.touch_updated_at();

-- ===========================================================================
-- Usage: one row per change or AI call, for the daily limits (limits.go). Teachers may add rows
-- (as themselves) but never change or delete them.
-- ===========================================================================

create table if not exists public.mcp_usage (
  id bigint generated always as identity primary key,
  user_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  tool text not null check (char_length(tool) between 1 and 60),
  is_change boolean not null default false,
  model text check (model is null or char_length(model) <= 80),
  input_tokens integer not null default 0 check (input_tokens >= 0),
  output_tokens integer not null default 0 check (output_tokens >= 0),
  cost_usd numeric(12, 6) not null default 0 check (cost_usd >= 0),
  created_at timestamptz not null default now()
);
create index if not exists mcp_usage_user_day on public.mcp_usage (user_id, created_at);

-- Saved AI markings (the same essay marked again within 7 days costs nothing).
create table if not exists public.response_cache (
  key text primary key,
  kind text not null,
  response jsonb not null,
  created_at timestamptz not null default now()
);
create index if not exists response_cache_created_idx on public.response_cache (created_at);

-- ===========================================================================
-- Row-level security
-- ===========================================================================

alter table public.organizations enable row level security;
alter table public.teachers enable row level security;
alter table public.server_settings enable row level security;
alter table public.classes enable row level security;
alter table public.class_students enable row level security;
alter table public.class_sets enable row level security;
alter table public.class_set_pages enable row level security;
alter table public.quiz_sets enable row level security;
alter table public.quiz_questions enable row level security;
alter table public.tours enable row level security;
alter table public.mcp_usage enable row level security;
alter table public.response_cache enable row level security; -- no policies: only the functions below

drop policy if exists "Anyone signed in can read organizations" on public.organizations;
create policy "Anyone signed in can read organizations" on public.organizations
  for select to authenticated using (true);

drop policy if exists "Teachers see themselves; admins see everyone" on public.teachers;
create policy "Teachers see themselves; admins see everyone" on public.teachers
  for select to authenticated using (user_id = (select auth.uid()) or (select public.is_admin()));

-- Own rows only, and only while you are a teacher (the "Only teachers" rules are RESTRICTIVE:
-- they must hold as well as the owner rule).
drop policy if exists "Teachers manage their own classes" on public.classes;
create policy "Teachers manage their own classes" on public.classes to authenticated
  using (created_by = (select auth.uid())) with check (created_by = (select auth.uid()));
drop policy if exists "Only teachers: classes" on public.classes;
create policy "Only teachers: classes" on public.classes as restrictive to authenticated
  using ((select public.is_teacher())) with check ((select public.is_teacher()));

drop policy if exists "Teachers manage their own students" on public.class_students;
create policy "Teachers manage their own students" on public.class_students to authenticated
  using (created_by = (select auth.uid())) with check (created_by = (select auth.uid()));
drop policy if exists "Only teachers: class students" on public.class_students;
create policy "Only teachers: class students" on public.class_students as restrictive to authenticated
  using ((select public.is_teacher())) with check ((select public.is_teacher()));

drop policy if exists "Teachers manage their own class sets" on public.class_sets;
create policy "Teachers manage their own class sets" on public.class_sets to authenticated
  using (created_by = (select auth.uid())) with check (created_by = (select auth.uid()));
drop policy if exists "Only teachers: class sets" on public.class_sets;
create policy "Only teachers: class sets" on public.class_sets as restrictive to authenticated
  using ((select public.is_teacher())) with check ((select public.is_teacher()));

drop policy if exists "Teachers manage their own class set pages" on public.class_set_pages;
create policy "Teachers manage their own class set pages" on public.class_set_pages to authenticated
  using (created_by = (select auth.uid())) with check (created_by = (select auth.uid()));
drop policy if exists "Only teachers: class set pages" on public.class_set_pages;
create policy "Only teachers: class set pages" on public.class_set_pages as restrictive to authenticated
  using ((select public.is_teacher())) with check ((select public.is_teacher()));

drop policy if exists "Teachers manage their own quiz sets" on public.quiz_sets;
create policy "Teachers manage their own quiz sets" on public.quiz_sets to authenticated
  using (host_id = (select auth.uid()) and (select public.is_teacher()))
  with check (host_id = (select auth.uid()) and (select public.is_teacher()));

drop policy if exists "Teachers manage their own quiz questions" on public.quiz_questions;
create policy "Teachers manage their own quiz questions" on public.quiz_questions to authenticated
  using (exists (select 1 from public.quiz_sets s where s.id = quiz_questions.set_id and s.host_id = (select auth.uid())))
  with check (exists (select 1 from public.quiz_sets s where s.id = quiz_questions.set_id and s.host_id = (select auth.uid())));

drop policy if exists "Teachers manage their own tours" on public.tours;
create policy "Teachers manage their own tours" on public.tours to authenticated
  using (host_id = (select auth.uid()) and (select public.is_teacher()))
  with check (host_id = (select auth.uid()) and (select public.is_teacher()));

drop policy if exists "mcp_usage: read own rows, admins read all" on public.mcp_usage;
create policy "mcp_usage: read own rows, admins read all" on public.mcp_usage
  for select to authenticated using (user_id = (select auth.uid()) or (select public.is_admin()));
drop policy if exists "mcp_usage: teachers add their own rows" on public.mcp_usage;
create policy "mcp_usage: teachers add their own rows" on public.mcp_usage
  for insert to authenticated with check (user_id = (select auth.uid()) and (select public.is_teacher()));

-- ===========================================================================
-- Functions the server calls (each a single transaction: count the change, then save)
-- ===========================================================================

-- kiko_count_change: one change for today's limit, or "daily_limit" when it is used up.
create or replace function public.kiko_count_change(p_tool text, p_daily_limit integer) returns void
language plpgsql set search_path = '' as $$
declare
  v_used integer;
begin
  -- One at a time per teacher until this transaction ends.
  perform pg_advisory_xact_lock(hashtextextended('kiko_count_change:' || coalesce((select auth.uid())::text, ''), 0));
  select count(*) into v_used
  from public.mcp_usage u
  where u.user_id = (select auth.uid())
    and u.is_change
    and u.created_at >= date_trunc('day', now() at time zone 'utc') at time zone 'utc';
  if v_used >= p_daily_limit then
    raise exception using
      errcode = 'PT429',
      message = format('You''ve reached today''s limit of %s changes. It resets at midnight (UTC).', p_daily_limit),
      detail = 'daily_limit';
  end if;
  insert into public.mcp_usage (tool, is_change) values (p_tool, true);
end;
$$;

create or replace function public.my_mcp_usage_today()
returns table (changes integer, ai_calls integer, cost_usd numeric)
language sql stable set search_path = '' as $$
  select
    (count(*) filter (where u.is_change))::integer,
    (count(*) filter (where u.model is not null))::integer,
    coalesce(sum(u.cost_usd), 0)
  from public.mcp_usage u
  where u.user_id = (select auth.uid())
    and u.created_at >= date_trunc('day', now() at time zone 'utc') at time zone 'utc';
$$;

create or replace function public.kiko_create_quiz_set(p_set jsonb, p_questions jsonb, p_tool text, p_daily_limit integer)
returns uuid language plpgsql set search_path = '' as $$
declare
  v_id uuid;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  insert into public.quiz_sets (name, levels, grammar, quiz_count, class_id)
  select s.name, s.levels, coalesce(s.grammar, '{}'), s.quiz_count, s.class_id
  from jsonb_populate_record(null::public.quiz_sets, p_set) s
  returning id into v_id;
  insert into public.quiz_questions (set_id, quiz, position, level, kind, prompt, options, answer, why)
  select v_id, q.quiz, q.position, q.level, q.kind, q.prompt, q.options, q.answer, q.why
  from jsonb_populate_recordset(null::public.quiz_questions, p_questions) q;
  return v_id;
end;
$$;

create or replace function public.kiko_add_quiz_questions(
  p_set_id uuid, p_quiz integer, p_questions jsonb, p_tool text, p_daily_limit integer, p_max_per_quiz integer
) returns void language plpgsql set search_path = '' as $$
declare
  v_count integer;
  v_existing integer;
  v_last integer;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  select s.quiz_count into v_count from public.quiz_sets s where s.id = p_set_id for update;
  if not found then
    raise exception using errcode = 'PT404', message = 'I couldn''t find that quiz set in your account.', detail = 'not_found';
  end if;
  select count(*), coalesce(max(q.position), 0) into v_existing, v_last
  from public.quiz_questions q where q.set_id = p_set_id and q.quiz = p_quiz;
  if v_existing + jsonb_array_length(p_questions) > p_max_per_quiz then
    raise exception using
      errcode = 'PT422', message = format('A quiz can have at most %s questions.', p_max_per_quiz), detail = 'too_many_items';
  end if;
  insert into public.quiz_questions (set_id, quiz, position, level, kind, prompt, options, answer, why)
  select p_set_id, p_quiz, v_last + e.n, q.level, q.kind, q.prompt, q.options, q.answer, q.why
  from jsonb_array_elements(p_questions) with ordinality as e(item, n),
    lateral jsonb_populate_record(null::public.quiz_questions, e.item) q;
  if p_quiz > v_count then
    update public.quiz_sets set quiz_count = p_quiz where id = p_set_id;
  end if;
end;
$$;

create or replace function public.kiko_insert_marked_pages(p_set_id uuid, p_first_page integer, p_pages jsonb)
returns void language sql set search_path = '' as $$
  insert into public.class_set_pages (
    set_id, page_number, student_name, student_key, student_id, photo_path, status, transcript, sheet,
    feedback, cefr_level, area_levels, reading_checked, marked_by
  )
  select p_set_id, p_first_page + e.n - 1, p.student_name, p.student_key, p.student_id, coalesce(p.photo_path, ''),
    coalesce(p.status, 'done'), p.transcript, p.sheet, p.feedback, p.cefr_level, p.area_levels,
    coalesce(p.reading_checked, true), coalesce(p.marked_by, 'assistant')
  from jsonb_array_elements(p_pages) with ordinality as e(item, n),
    lateral jsonb_populate_record(null::public.class_set_pages, e.item) p;
$$;

create or replace function public.kiko_save_marked_essays(p_set jsonb, p_pages jsonb, p_tool text, p_daily_limit integer)
returns uuid language plpgsql set search_path = '' as $$
declare
  v_id uuid;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  insert into public.class_sets (class_id, course, title, class_name, level, task, grammar_focus, file_name, page_count)
  select s.class_id, coalesce(s.course, 'general'), s.title, s.class_name, s.level, s.task, s.grammar_focus,
    coalesce(s.file_name, ''), jsonb_array_length(p_pages)
  from jsonb_populate_record(null::public.class_sets, p_set) s
  returning id into v_id;
  perform public.kiko_insert_marked_pages(v_id, 1, p_pages);
  return v_id;
end;
$$;

create or replace function public.kiko_add_marked_essays(p_set_id uuid, p_pages jsonb, p_tool text, p_daily_limit integer)
returns void language plpgsql set search_path = '' as $$
declare
  v_last integer;
begin
  perform public.kiko_count_change(p_tool, p_daily_limit);
  perform 1 from public.class_sets s where s.id = p_set_id for update;
  if not found then
    raise exception using errcode = 'PT404', message = 'I couldn''t find that class set in your account.', detail = 'not_found';
  end if;
  select coalesce(max(p.page_number), 0) into v_last from public.class_set_pages p where p.set_id = p_set_id;
  perform public.kiko_insert_marked_pages(p_set_id, v_last + 1, p_pages);
  update public.class_sets set page_count = v_last + jsonb_array_length(p_pages) where id = p_set_id;
end;
$$;

-- A saved AI marking, for 7 days (the key includes the teacher, so nobody reads another's).
create or replace function public.kiko_kept_marking(p_hash text) returns jsonb
language sql stable security definer set search_path = '' as $$
  select c.response from public.response_cache c
  where public.is_teacher()
    and c.key = 'mark_essay:' || (select auth.uid())::text || ':' || p_hash
    and c.created_at > now() - interval '7 days';
$$;

create or replace function public.kiko_keep_marking(p_hash text, p_result jsonb) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not public.is_teacher() then
    raise exception using errcode = 'PT403', message = 'Only teachers can do this.', detail = 'teachers_only';
  end if;
  if p_hash !~ '^[0-9a-f]{64}$' or octet_length(p_result::text) > 200000 then
    raise exception using errcode = 'PT422', message = 'That marking can''t be kept.', detail = 'invalid_body';
  end if;
  insert into public.response_cache (key, kind, response)
  values ('mark_essay:' || (select auth.uid())::text || ':' || p_hash, 'mark_essay', p_result)
  on conflict (key) do update set response = excluded.response, created_at = now();
end;
$$;

-- ===========================================================================
-- Who may call what. Signed-in users only ("authenticated"); RLS decides the rows.
-- ===========================================================================

revoke all on all tables in schema public from anon;
grant select on public.organizations to authenticated;
grant select on public.teachers to authenticated;
grant select, insert, update, delete on public.classes, public.class_students, public.class_sets,
  public.class_set_pages, public.quiz_sets, public.quiz_questions, public.tours to authenticated;
grant select, insert on public.mcp_usage to authenticated;
revoke all on public.response_cache, public.server_settings from anon, authenticated;

do $$
declare
  f text;
begin
  foreach f in array array[
    'kiko_become_teacher(text)', 'kiko_count_change(text, integer)', 'my_mcp_usage_today()',
    'kiko_create_quiz_set(jsonb, jsonb, text, integer)',
    'kiko_add_quiz_questions(uuid, integer, jsonb, text, integer, integer)',
    'kiko_insert_marked_pages(uuid, integer, jsonb)', 'kiko_save_marked_essays(jsonb, jsonb, text, integer)',
    'kiko_add_marked_essays(uuid, jsonb, text, integer)', 'kiko_kept_marking(text)', 'kiko_keep_marking(text, jsonb)'
  ] loop
    execute format('revoke all on function public.%s from public, anon', f);
    execute format('grant execute on function public.%s to authenticated', f);
  end loop;
end $$;
