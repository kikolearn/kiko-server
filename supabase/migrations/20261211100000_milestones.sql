-- Milestones: how far new teachers get (signed up → assistant used → made something → started a
-- game → someone joined). One row per teacher per milestone, the first time only. Kept when the
-- account is deleted (user_id becomes null), so the counts survive clean-ups. No names or emails.
-- Admins see the counts on /teach/stats (kiko_milestone_counts). Safe to run twice.

create table if not exists public.kiko_milestones (
  id bigint generated always as identity primary key,
  user_id uuid references auth.users (id) on delete set null,
  milestone text not null check (milestone in
    ('signed_up', 'assistant_used', 'made_something', 'game_started', 'player_joined')),
  reached_at timestamptz not null default now(),
  unique (user_id, milestone)
);
create index if not exists kiko_milestones_when on public.kiko_milestones (milestone, reached_at);
alter table public.kiko_milestones enable row level security;
-- No policies: nobody reads or writes the table directly; only the functions below.

-- Notes a milestone for a teacher (first time only).
create or replace function public.kiko_reach(p_user uuid, p_milestone text) returns void
language sql security definer set search_path = '' as $$
  insert into public.kiko_milestones (user_id, milestone) values (p_user, p_milestone)
  on conflict (user_id, milestone) do nothing;
$$;
revoke all on function public.kiko_reach(uuid, text) from public, anon, authenticated;

-- The server calls this the first time a teacher's AI assistant uses a tool.
create or replace function public.kiko_note_assistant_used() returns void
language plpgsql security definer set search_path = '' as $$
begin
  if exists (select 1 from public.teachers where user_id = auth.uid()) then
    perform public.kiko_reach(auth.uid(), 'assistant_used');
  end if;
end;
$$;
revoke all on function public.kiko_note_assistant_used() from public, anon;
grant execute on function public.kiko_note_assistant_used() to authenticated;

-- Triggers. The example quiz and tour a new teacher gets are made in the same transaction as their
-- teacher row (same now()), so they don't count as "made something".
create or replace function public.kiko_milestone_trigger() returns trigger
language plpgsql security definer set search_path = '' as $$
declare
  v_user uuid;
begin
  if tg_table_name = 'teachers' then
    perform public.kiko_reach(new.user_id, 'signed_up');
  elsif tg_table_name in ('quiz_sets', 'tours', 'question_sets') then
    -- (Each field is read in its own branch: plpgsql checks every field a statement names.)
    if tg_table_name = 'question_sets' then
      v_user := new.owner_id;
    else
      v_user := new.host_id;
    end if;
    if not exists (select 1 from public.teachers t where t.user_id = v_user and t.created_at = new.created_at) then
      perform public.kiko_reach(v_user, 'made_something');
    end if;
  elsif tg_table_name = 'games' then
    perform public.kiko_reach(new.host_id, 'game_started');
  elsif tg_table_name = 'players' then
    select g.host_id into v_user from public.games g where g.id = new.game_id;
    if v_user is not null then
      perform public.kiko_reach(v_user, 'player_joined');
    end if;
  end if;
  return null;
end;
$$;
revoke all on function public.kiko_milestone_trigger() from public, anon, authenticated;

drop trigger if exists kiko_milestone on public.teachers;
create trigger kiko_milestone after insert on public.teachers for each row execute function public.kiko_milestone_trigger();
drop trigger if exists kiko_milestone on public.quiz_sets;
create trigger kiko_milestone after insert on public.quiz_sets for each row execute function public.kiko_milestone_trigger();
drop trigger if exists kiko_milestone on public.tours;
create trigger kiko_milestone after insert on public.tours for each row execute function public.kiko_milestone_trigger();
drop trigger if exists kiko_milestone on public.question_sets;
create trigger kiko_milestone after insert on public.question_sets for each row execute function public.kiko_milestone_trigger();
drop trigger if exists kiko_milestone on public.games;
create trigger kiko_milestone after insert on public.games for each row execute function public.kiko_milestone_trigger();
drop trigger if exists kiko_milestone on public.players;
create trigger kiko_milestone after insert on public.players for each row execute function public.kiko_milestone_trigger();

-- What already happened before this migration (first run only adds; reruns change nothing).
insert into public.kiko_milestones (user_id, milestone, reached_at)
select user_id, 'signed_up', created_at from public.teachers
on conflict (user_id, milestone) do nothing;
insert into public.kiko_milestones (user_id, milestone, reached_at)
select x.host, 'made_something', min(x.at) from (
  select q.host_id host, q.created_at at from public.quiz_sets q
  union all select o.host_id, o.created_at from public.tours o
  union all select s.owner_id, s.created_at from public.question_sets s
) x join public.teachers t on t.user_id = x.host and t.created_at <> x.at
group by x.host
on conflict (user_id, milestone) do nothing;
insert into public.kiko_milestones (user_id, milestone, reached_at)
select host_id, 'game_started', min(created_at) from public.games group by host_id
on conflict (user_id, milestone) do nothing;
insert into public.kiko_milestones (user_id, milestone, reached_at)
select g.host_id, 'player_joined', min(p.joined_at) from public.players p join public.games g on g.id = p.game_id
group by g.host_id
on conflict (user_id, milestone) do nothing;

-- Counts for admins: how many teachers reached each milestone in the last 7 and 30 days, and ever.
create or replace function public.kiko_milestone_counts()
returns table (milestone text, last_7_days bigint, last_30_days bigint, ever bigint)
language plpgsql stable security definer set search_path = '' as $$
begin
  if not public.is_admin() then
    raise exception using errcode = 'PT403', message = 'Only admins can see these numbers.', detail = 'admins_only';
  end if;
  return query
  select m.name,
         count(k.id) filter (where k.reached_at > now() - interval '7 days'),
         count(k.id) filter (where k.reached_at > now() - interval '30 days'),
         count(k.id)
  from unnest(array['signed_up', 'assistant_used', 'made_something', 'game_started', 'player_joined'])
       with ordinality as m(name, n)
  left join public.kiko_milestones k on k.milestone = m.name
  group by m.name, m.n
  order by m.n;
end;
$$;
revoke all on function public.kiko_milestone_counts() from public, anon;
grant execute on function public.kiko_milestone_counts() to authenticated;

-- The signed-in teacher's own milestones (for the "Connect your AI assistant" status on /teach).
create or replace function public.kiko_my_milestones() returns setof text
language sql stable security definer set search_path = '' as $$
  select milestone from public.kiko_milestones where user_id = auth.uid();
$$;
revoke all on function public.kiko_my_milestones() from public, anon;
grant execute on function public.kiko_my_milestones() to authenticated;
