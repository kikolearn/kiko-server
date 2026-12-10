-- Kiko server: safer defaults for servers open to the internet (10 Dec 2026 review).
--
-- 1. kiko_ai_spend_today_total: what every teacher together has spent on AI today, so the server
--    can stop at its own daily total (AI_SPEND_USD_PER_DAY_TOTAL), whoever is asking. Only the sum
--    is returned: no teacher sees another's usage.
-- 2. New teachers get the 'guest_teacher' role (low limits) unless the owner chooses 'teacher'.
--    Applied once (guest_default_applied), so an owner who later chooses 'teacher' keeps it:
--    migrations run again every time the docker-compose stack starts.
-- Safe to run twice.

create or replace function public.kiko_ai_spend_today_total() returns numeric
language sql stable security definer set search_path = '' as $$
  select coalesce(sum(u.cost_usd), 0)
  from public.mcp_usage u
  where u.model is not null
    and u.created_at >= date_trunc('day', now() at time zone 'utc') at time zone 'utc';
$$;
revoke all on function public.kiko_ai_spend_today_total() from public, anon;
grant execute on function public.kiko_ai_spend_today_total() to authenticated;

alter table public.server_settings alter column new_teacher_role set default 'guest_teacher';
alter table public.server_settings add column if not exists guest_default_applied boolean not null default false;
update public.server_settings
set new_teacher_role = 'guest_teacher', guest_default_applied = true
where not guest_default_applied;
