-- Lesson plans: a theme for the whole lesson (13 Dec 2026). The plan's level and theme replace
-- each activity's own when the lesson runs (quiz weeks and tours keep their own content).
-- week = the school's weekly theme, 1 to 16 (the same numbers as sessions.week); null = none.
-- focus = a few words that narrow the theme for every activity (e.g. "Italy"); '' = none.
-- Safe to run twice.

alter table public.lesson_plans add column if not exists week smallint
  check (week between 1 and 16);
alter table public.lesson_plans add column if not exists focus text not null default ''
  check (char_length(focus) <= 80);

-- Shared plans show and copy the theme too.
create or replace function public.lesson_plan_by_code(p_code text) returns jsonb
language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'id', p.id, 'name', p.name, 'purpose', p.purpose, 'level', p.level, 'week', p.week, 'focus', p.focus,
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
  insert into public.lesson_plans (owner_id, name, purpose, level, week, focus, auto_next, keep_groups,
                                   copied_from, copied_from_name, copied_from_owner)
  values (v_uid, v_from.name, v_from.purpose, v_from.level, v_from.week, v_from.focus, v_from.auto_next, v_from.keep_groups,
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

