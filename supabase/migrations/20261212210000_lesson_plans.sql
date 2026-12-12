-- Kiko server: lesson plans (12 Dec 2026, issue #320).
--
-- A lesson plan is a teacher's ordered list of activities for one lesson (a speaking game, a
-- grammar quiz, conversation rounds, a walking tour ...), made before class and played one after
-- the other. Each step keeps the activity's kind and the settings its own setup page saves, so the
-- plan knows nothing about any one activity: a new activity can be a step without a database change.
-- Sharing works as for question sets:
--   private  only the owner sees it
--   link     anyone with its share code can see it and copy it into their own plans (the copy
--            names the original)
--   public   listed for everyone ("picks"); only an admin can make a plan public
-- Teachers change their own plans straight through PostgREST (RLS decides); reading a shared plan
-- by its code and copying it go through the two functions at the end.
-- Safe to run twice.

-- ===========================================================================
-- Settings (change them here; the server's tools use the same numbers)
-- ===========================================================================
-- Most steps in one plan: 30 (kiko_check_plan_step_count).
-- Lengths: name 80, purpose 200, step kind 40, step summary 200, step settings 8000 bytes.

-- ===========================================================================
-- Tables
-- ===========================================================================

create table if not exists public.lesson_plans (
  id uuid primary key default gen_random_uuid(),
  owner_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  organization_id uuid references public.organizations (id) on delete set null,
  name text not null check (char_length(btrim(name)) between 1 and 80),
  -- One line on what the lesson is for ("Food and the past simple").
  purpose text not null default '' check (char_length(purpose) <= 200),
  -- The CEFR level it suits; null = any.
  level text check (level in ('A1', 'A2', 'B1', 'B2', 'C1', 'C2')),
  -- The owner's class it was made for (scores and the class picker); not copied with the plan.
  class_id uuid references public.classes (id) on delete set null,
  -- false: the teacher taps Next; true: the next activity starts when one ends.
  auto_next boolean not null default false,
  -- true: groups carry over from one activity to the next (then mix as usual).
  keep_groups boolean not null default true,
  sharing text not null default 'private' check (sharing in ('private', 'link', 'public')),
  share_code text unique check (share_code ~ '^[A-Z2-9]{8}$'),
  copied_from uuid references public.lesson_plans (id) on delete set null,
  copied_from_name text,
  copied_from_owner text,
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index if not exists lesson_plans_owner_idx on public.lesson_plans (owner_id, created_at);
create index if not exists lesson_plans_public_idx on public.lesson_plans (sharing) where sharing = 'public';

create table if not exists public.lesson_plan_steps (
  id uuid primary key default gen_random_uuid(),
  plan_id uuid not null references public.lesson_plans (id) on delete cascade,
  position integer not null default 0,
  -- Which activity: 'talk-rounds', 'general-english', 'hot-seat', 'explain-it', 'quiz', 'tour' ...
  kind text not null check (kind ~ '^[a-z][a-z0-9-]{1,39}$'),
  -- One line for the plan's list ("My set 'Food memories' · 4 rounds × 2 min").
  summary text not null default '' check (char_length(summary) <= 200),
  -- The settings the activity's setup page saved (level, minutes, flags ...).
  settings jsonb not null default '{}'::jsonb
    check (jsonb_typeof(settings) = 'object' and octet_length(settings::text) <= 8000),
  created_at timestamptz not null default now()
);
create index if not exists lesson_plan_steps_plan_idx on public.lesson_plan_steps (plan_id, position);

-- ===========================================================================
-- Rules kept by triggers
-- ===========================================================================

create or replace function public.kiko_new_plan_share_code() returns text
language plpgsql volatile set search_path = '' as $$
declare
  v_code text;
begin
  loop
    select string_agg(substr('ABCDEFGHJKLMNPQRSTUVWXYZ23456789', 1 + floor(random() * 32)::integer, 1), '')
      into v_code from generate_series(1, 8);
    exit when not exists (select 1 from public.lesson_plans where share_code = v_code);
  end loop;
  return v_code;
end;
$$;

-- Before a plan is saved: the owner can't be changed, only an admin makes a plan public, a shared
-- plan gets a share code, the class must be the owner's, and the organization is filled in.
create or replace function public.kiko_lesson_plan_rules() returns trigger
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
      message = 'Only an admin can make a lesson plan public. Share it with a link instead.';
  end if;
  if new.class_id is not null
     and not exists (select 1 from public.classes c where c.id = new.class_id and c.created_by = new.owner_id) then
    new.class_id := null;
  end if;
  if new.sharing <> 'private' and new.share_code is null then
    new.share_code := public.kiko_new_plan_share_code();
  end if;
  new.name := btrim(new.name);
  new.updated_at := now();
  return new;
end;
$$;
drop trigger if exists lesson_plans_rules on public.lesson_plans;
create trigger lesson_plans_rules before insert or update on public.lesson_plans
  for each row execute function public.kiko_lesson_plan_rules();

-- At most 30 steps in a plan.
create or replace function public.kiko_check_plan_step_count() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  if exists (select 1 from public.lesson_plan_steps s where s.plan_id in (select plan_id from new_rows)
             group by s.plan_id having count(*) > 30) then
    raise exception using errcode = 'PT422', detail = 'too_many_items', message = 'A lesson plan can have at most 30 activities.';
  end if;
  return null;
end;
$$;
drop trigger if exists lesson_plan_steps_count on public.lesson_plan_steps;
create trigger lesson_plan_steps_count after insert on public.lesson_plan_steps
  referencing new table as new_rows for each statement execute function public.kiko_check_plan_step_count();

-- A change to a step counts as a change to its plan (lists sort by updated_at).
create or replace function public.kiko_touch_lesson_plan() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  update public.lesson_plans set updated_at = now()
  where id = coalesce(new.plan_id, old.plan_id);
  return null;
end;
$$;
drop trigger if exists lesson_plan_steps_touch on public.lesson_plan_steps;
create trigger lesson_plan_steps_touch after insert or update or delete on public.lesson_plan_steps
  for each row execute function public.kiko_touch_lesson_plan();

-- ===========================================================================
-- Row-level security
-- ===========================================================================

create or replace function public.kiko_owns_lesson_plan(p_plan_id uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.lesson_plans p where p.id = p_plan_id and p.owner_id = auth.uid());
$$;
create or replace function public.kiko_lesson_plan_is_public(p_plan_id uuid) returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.lesson_plans p where p.id = p_plan_id and p.sharing = 'public' and p.active);
$$;

alter table public.lesson_plans enable row level security;
alter table public.lesson_plan_steps enable row level security;

drop policy if exists "Lesson plans: own and public" on public.lesson_plans;
create policy "Lesson plans: own and public" on public.lesson_plans for select to anon, authenticated
  using (owner_id = (select auth.uid()) or (sharing = 'public' and active));
drop policy if exists "Lesson plans: teachers add their own" on public.lesson_plans;
create policy "Lesson plans: teachers add their own" on public.lesson_plans for insert to authenticated
  with check (owner_id = (select auth.uid()) and (select public.is_teacher()));
drop policy if exists "Lesson plans: change own" on public.lesson_plans;
create policy "Lesson plans: change own" on public.lesson_plans for update to authenticated
  using (owner_id = (select auth.uid())) with check (owner_id = (select auth.uid()));
drop policy if exists "Lesson plans: delete own" on public.lesson_plans;
create policy "Lesson plans: delete own" on public.lesson_plans for delete to authenticated
  using (owner_id = (select auth.uid()));

drop policy if exists "Plan steps: own and public plans" on public.lesson_plan_steps;
create policy "Plan steps: own and public plans" on public.lesson_plan_steps for select to anon, authenticated
  using (public.kiko_owns_lesson_plan(plan_id) or public.kiko_lesson_plan_is_public(plan_id));
drop policy if exists "Plan steps: add to own plans" on public.lesson_plan_steps;
create policy "Plan steps: add to own plans" on public.lesson_plan_steps for insert to authenticated
  with check (public.kiko_owns_lesson_plan(plan_id));
drop policy if exists "Plan steps: change in own plans" on public.lesson_plan_steps;
create policy "Plan steps: change in own plans" on public.lesson_plan_steps for update to authenticated
  using (public.kiko_owns_lesson_plan(plan_id)) with check (public.kiko_owns_lesson_plan(plan_id));
drop policy if exists "Plan steps: delete from own plans" on public.lesson_plan_steps;
create policy "Plan steps: delete from own plans" on public.lesson_plan_steps for delete to authenticated
  using (public.kiko_owns_lesson_plan(plan_id));

revoke all on public.lesson_plans, public.lesson_plan_steps from anon;
grant select on public.lesson_plans, public.lesson_plan_steps to anon;
grant select, insert, update, delete on public.lesson_plans, public.lesson_plan_steps to authenticated;

-- ===========================================================================
-- Shared plans: read one by its code, copy it
-- ===========================================================================

-- lesson_plan_by_code: a shared (link or public) plan and its steps, by share code. Anyone may
-- call it. Null when there is no such shared plan.
create or replace function public.lesson_plan_by_code(p_code text) returns jsonb
language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'id', p.id, 'name', p.name, 'purpose', p.purpose, 'level', p.level,
    'auto_next', p.auto_next, 'keep_groups', p.keep_groups,
    'sharing', p.sharing, 'share_code', p.share_code,
    'owner_name', (select t.display_name from public.teachers t where t.user_id = p.owner_id),
    'copied_from_name', p.copied_from_name, 'copied_from_owner', p.copied_from_owner,
    'steps', coalesce((
      select jsonb_agg(jsonb_build_object('kind', s.kind, 'summary', s.summary, 'settings', s.settings)
                       order by s.position, s.created_at)
      from public.lesson_plan_steps s where s.plan_id = p.id), '[]'::jsonb))
  from public.lesson_plans p
  where p.share_code = upper(btrim(p_code)) and p.sharing <> 'private' and p.active;
$$;
revoke all on function public.lesson_plan_by_code(text) from public;
grant execute on function public.lesson_plan_by_code(text) to anon, authenticated;

-- kiko_copy_lesson_plan: copies a shared plan (by its share code) into the caller's own plans, as
-- a private plan that names the original. Teachers only. Returns the new plan's id. (Quiz sets and
-- tours the steps use are copied by the app/server afterwards: issue #324.)
create or replace function public.kiko_copy_lesson_plan(p_code text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_from public.lesson_plans;
  v_new uuid;
begin
  if v_uid is null or not public.is_teacher() then
    raise exception using errcode = 'PT403', detail = 'teachers_only', message = 'Only teachers can copy lesson plans.';
  end if;
  select * into v_from from public.lesson_plans p
  where p.share_code = upper(btrim(p_code)) and p.sharing <> 'private' and p.active;
  if not found then
    raise exception using errcode = 'PT404', detail = 'not_found', message = 'There is no shared lesson plan with that code.';
  end if;
  insert into public.lesson_plans (owner_id, name, purpose, level, auto_next, keep_groups,
                                   copied_from, copied_from_name, copied_from_owner)
  values (v_uid, v_from.name, v_from.purpose, v_from.level, v_from.auto_next, v_from.keep_groups,
          v_from.id, v_from.name, (select t.display_name from public.teachers t where t.user_id = v_from.owner_id))
  returning id into v_new;
  insert into public.lesson_plan_steps (plan_id, position, kind, summary, settings)
  select v_new, row_number() over (order by s.position, s.created_at), s.kind, s.summary, s.settings
  from public.lesson_plan_steps s where s.plan_id = v_from.id;
  return v_new;
end;
$$;
revoke all on function public.kiko_copy_lesson_plan(text) from public, anon;
grant execute on function public.kiko_copy_lesson_plan(text) to authenticated;

revoke all on function public.kiko_new_plan_share_code() from public, anon, authenticated;
revoke all on function public.kiko_owns_lesson_plan(uuid), public.kiko_lesson_plan_is_public(uuid) from public;
grant execute on function public.kiko_owns_lesson_plan(uuid), public.kiko_lesson_plan_is_public(uuid) to anon, authenticated;
