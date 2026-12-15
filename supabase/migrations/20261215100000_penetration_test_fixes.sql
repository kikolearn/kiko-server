-- Fixes from the penetration test of 15 Dec 2026 (docs/penetration-test.md). Safe to run twice.
--
-- 1. The server-wide AI spending total trusted every usage row. Teachers may add their own usage
--    rows (the server writes them as the teacher), so one teacher could add a made-up row costing
--    $500 and switch the AI marker off for every teacher until midnight. Now each teacher counts
--    for at most their own role's daily allowance, which the server passes in (p_caps, e.g.
--    {"admin": 5, "teacher": 1, "guest_teacher": 0.1}). Made-up rows can then do no more than the
--    teacher's own real marking could. The old function without p_caps stays for older servers.
-- 2. A teacher could put their quiz set, tour, class set or student into ANOTHER teacher's class
--    (any class id was accepted). Now the class must be the teacher's own (lesson plans already
--    had this rule).

create or replace function public.kiko_ai_spend_today_total(p_caps jsonb) returns numeric
language sql stable security definer set search_path = '' as $$
  select coalesce(sum(least(per_teacher.spent, coalesce((p_caps ->> per_teacher.role)::numeric, 0))), 0)
  from (
    select u.user_id, coalesce(t.role, '') as role, sum(u.cost_usd) as spent
    from public.mcp_usage u
    left join public.teachers t on t.user_id = u.user_id
    where u.model is not null
      and u.created_at >= date_trunc('day', now() at time zone 'utc') at time zone 'utc'
    group by u.user_id, t.role
  ) per_teacher;
$$;
revoke all on function public.kiko_ai_spend_today_total(jsonb) from public, anon;
grant execute on function public.kiko_ai_spend_today_total(jsonb) to authenticated;

create or replace function public.kiko_own_class_only() returns trigger
language plpgsql security definer set search_path = '' as $$
begin
  if new.class_id is not null
     and auth.uid() is not null
     and (tg_op = 'INSERT' or new.class_id is distinct from old.class_id)
     and not exists (select 1 from public.classes c where c.id = new.class_id and c.created_by = auth.uid()) then
    raise exception using errcode = 'PT404', detail = 'not_found',
      message = 'That class isn''t one of yours (see list_classes).';
  end if;
  return new;
end;
$$;
revoke all on function public.kiko_own_class_only() from public, anon, authenticated;

drop trigger if exists own_class_only on public.quiz_sets;
create trigger own_class_only before insert or update of class_id on public.quiz_sets
  for each row execute function public.kiko_own_class_only();
drop trigger if exists own_class_only on public.tours;
create trigger own_class_only before insert or update of class_id on public.tours
  for each row execute function public.kiko_own_class_only();
drop trigger if exists own_class_only on public.class_sets;
create trigger own_class_only before insert or update of class_id on public.class_sets
  for each row execute function public.kiko_own_class_only();
drop trigger if exists own_class_only on public.class_students;
create trigger own_class_only before insert or update of class_id on public.class_students
  for each row execute function public.kiko_own_class_only();
