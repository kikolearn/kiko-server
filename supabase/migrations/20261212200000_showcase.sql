-- Kiko server: the showcase. A few hand-picked quizzes, tours and question sets that anyone can
-- try from a link that never closes (/showcase lists them, /s/{name} opens one).
--
-- An admin taps "Add to showcase" on one of their things. The server COPIES it into the showcase
-- owner's account (server_settings.showcase_owner, or the admin themselves when that is empty), so
-- deleting or changing the original never breaks a posted link. A quiz or tour gets a game that
-- never closes (games.showcase); a question set becomes a public set ("Kiko picks").
--
-- Players of a showcase game are kept SHOWCASE_PLAYER_DAYS (30) days, then their names and
-- answers are deleted (done while someone joins, so no scheduled job is needed). A name that is
-- already taken in a showcase game gets a number ("Mai 2") instead of an error: strangers can't
-- agree names with each other.
-- Safe to run twice.

-- ===========================================================================
-- Tables
-- ===========================================================================

alter table public.server_settings add column if not exists showcase_owner uuid references auth.users (id) on delete set null;

-- A showcase game never closes. Teachers can't set this column (their insert/update grants on
-- games name other columns only).
alter table public.games add column if not exists showcase boolean not null default false;

alter table public.games drop constraint if exists games_open_at_most_14_days;
alter table public.games add constraint games_open_at_most_14_days
  check (showcase or closes_at <= created_at + interval '14 days') not valid;

create table if not exists public.showcase (
  id uuid primary key default gen_random_uuid(),
  -- The readable part of the link: /s/bruno-latour
  slug text not null unique check (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' and char_length(slug) <= 60),
  kind text not null check (kind in ('quiz', 'tour', 'question_set')),
  title text not null check (char_length(title) between 1 and 120),
  summary text not null default '' check (char_length(summary) <= 300),
  level text not null default '',
  size integer not null default 0, -- questions or stops
  game_id uuid references public.games (id) on delete cascade,
  question_set_id uuid references public.question_sets (id) on delete cascade,
  source_id uuid, -- the original it was copied from (no link: the original may be deleted)
  added_by uuid references auth.users (id) on delete set null,
  added_at timestamptz not null default now(),
  check ((kind = 'question_set') = (question_set_id is not null)),
  check ((kind in ('quiz', 'tour')) = (game_id is not null))
);
create index if not exists showcase_added_idx on public.showcase (added_at desc);

-- Nobody reads the table directly: the functions below say what is public.
alter table public.showcase enable row level security;
revoke all on public.showcase from anon, authenticated;

-- ===========================================================================
-- Adding and removing (admins, through the teacher pages)
-- ===========================================================================

-- A free link name made from a title: "Bruno Latour (C1)" → "bruno-latour-c1" (then -2, -3 ...).
create or replace function public.kiko_showcase_slug(p_title text) returns text
language plpgsql volatile set search_path = '' as $$
declare
  v_base text := left(trim(both '-' from regexp_replace(lower(coalesce(p_title, '')), '[^a-z0-9]+', '-', 'g')), 50);
  v_slug text;
  n integer := 1;
begin
  v_base := trim(both '-' from v_base);
  if v_base = '' then
    v_base := 'item';
  end if;
  v_slug := v_base;
  while exists (select 1 from public.showcase s where s.slug = v_slug) loop
    n := n + 1;
    v_slug := v_base || '-' || n;
  end loop;
  return v_slug;
end;
$$;

-- A game that never closes, for the showcase owner.
create or replace function public.kiko_showcase_game(p_owner uuid, p_kind text, p_id uuid, p_quiz integer, p_title text)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  v_id uuid;
begin
  for i in 1..5 loop
    begin
      insert into public.games (host_id, kind, quiz_set_id, quiz, tour_id, title, closes_at, showcase)
      values (p_owner, p_kind,
              case when p_kind = 'quiz' then p_id end, case when p_kind = 'quiz' then p_quiz end,
              case when p_kind = 'tour' then p_id end,
              left(p_title, 120), 'infinity', true)
      returning id into v_id;
      return v_id;
    exception when unique_violation then
      null; -- the random code was taken: try another
    end;
  end loop;
  raise exception 'no free game code';
end;
$$;

-- kiko_showcase_add: copies one of the caller's quiz sets, tours or question sets into the
-- showcase. Admins only. Returns the new entries: [{slug, title}] (a quiz set with several
-- quizzes gives one entry per quiz).
create or replace function public.kiko_showcase_add(p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_owner uuid;
  v_new uuid;
  v_title text;
  v_slug text;
  v_game uuid;
  v_out jsonb := '[]';
  v_set public.quiz_sets;
  v_tour public.tours;
  v_qs public.question_sets;
  v_quizzes integer;
  r record;
begin
  if v_uid is null or not public.is_admin() then
    raise exception using errcode = 'PT403', detail = 'not_allowed', message = 'Only an admin can add things to the showcase.';
  end if;
  if exists (select 1 from public.showcase s where s.source_id = p_id) then
    raise exception using errcode = 'PT409', detail = 'already_there', message = 'That is already in the showcase.';
  end if;
  select coalesce(s.showcase_owner, v_uid) into v_owner from public.server_settings s;
  v_owner := coalesce(v_owner, v_uid);

  if p_kind = 'quiz' then
    select * into v_set from public.quiz_sets s where s.id = p_id and (s.host_id = v_uid);
    if not found then
      raise exception using errcode = 'PT404', detail = 'not_found', message = 'I couldn''t find that quiz set in your account.';
    end if;
    v_new := gen_random_uuid();
    insert into public.quiz_sets (id, host_id, name, levels, grammar, quiz_count)
    values (v_new, v_owner, v_set.name, v_set.levels, v_set.grammar, v_set.quiz_count);
    insert into public.quiz_questions (set_id, quiz, position, level, kind, prompt, options, answer, why)
    select v_new, q.quiz, q.position, q.level, q.kind, q.prompt, q.options, q.answer, q.why
    from public.quiz_questions q where q.set_id = p_id;
    select count(distinct q.quiz) into v_quizzes from public.quiz_questions q where q.set_id = v_new;
    if v_quizzes = 0 then
      raise exception using errcode = 'PT422', detail = 'invalid_body', message = 'That quiz set has no questions yet.';
    end if;
    for r in select q.quiz, count(*) as n from public.quiz_questions q where q.set_id = v_new group by q.quiz order by q.quiz loop
      v_title := case when v_quizzes = 1 then v_set.name else v_set.name || ': Quiz ' || r.quiz end;
      v_game := public.kiko_showcase_game(v_owner, 'quiz', v_new, r.quiz, v_title);
      v_slug := public.kiko_showcase_slug(v_title);
      insert into public.showcase (slug, kind, title, summary, level, size, game_id, source_id, added_by)
      values (v_slug, 'quiz', left(v_title, 120),
              left(coalesce((select string_agg(value, '; ') from jsonb_each_text(v_set.grammar)), ''), 300),
              array_to_string(v_set.levels, ', '), r.n, v_game, p_id, v_uid);
      v_out := v_out || jsonb_build_array(jsonb_build_object('slug', v_slug, 'title', v_title));
    end loop;

  elsif p_kind = 'tour' then
    select * into v_tour from public.tours t where t.id = p_id and t.host_id = v_uid;
    if not found then
      raise exception using errcode = 'PT404', detail = 'not_found', message = 'I couldn''t find that tour in your account.';
    end if;
    v_new := gen_random_uuid();
    -- Every column copied, whatever later migrations add, with a new id and owner.
    insert into public.tours
    select (jsonb_populate_record(null::public.tours, to_jsonb(v_tour) || jsonb_build_object(
      'id', v_new, 'host_id', v_owner, 'class_id', null, 'created_at', now(), 'updated_at', now()))).*;
    v_game := public.kiko_showcase_game(v_owner, 'tour', v_new, null, v_tour.title);
    v_slug := public.kiko_showcase_slug(v_tour.title);
    insert into public.showcase (slug, kind, title, summary, level, size, game_id, source_id, added_by)
    values (v_slug, 'tour', v_tour.title, v_tour.description, v_tour.level, jsonb_array_length(v_tour.stops), v_game, p_id, v_uid);
    v_out := jsonb_build_array(jsonb_build_object('slug', v_slug, 'title', v_tour.title));

  elsif p_kind = 'question_set' then
    select * into v_qs from public.question_sets s where s.id = p_id and s.owner_id = v_uid;
    if not found then
      raise exception using errcode = 'PT404', detail = 'not_found', message = 'I couldn''t find that question set in your account.';
    end if;
    insert into public.question_sets (owner_id, name, purpose, levels, language, sharing)
    values (v_owner, v_qs.name, v_qs.purpose, v_qs.levels, v_qs.language, 'public')
    returning id into v_new;
    insert into public.set_questions (set_id, text, follow_ups, level, position)
    select v_new, q.text, q.follow_ups, q.level, q.position from public.set_questions q where q.set_id = p_id and q.active;
    v_slug := public.kiko_showcase_slug(v_qs.name);
    insert into public.showcase (slug, kind, title, summary, level, size, question_set_id, source_id, added_by)
    values (v_slug, 'question_set', v_qs.name, v_qs.purpose, array_to_string(v_qs.levels, ', '),
            (select count(*) from public.set_questions q where q.set_id = v_new), v_new, p_id, v_uid);
    v_out := jsonb_build_array(jsonb_build_object('slug', v_slug, 'title', v_qs.name));

  else
    raise exception using errcode = 'PT422', detail = 'invalid_body', message = 'The showcase takes a "quiz", "tour" or "question_set".';
  end if;
  return v_out;
end;
$$;

-- kiko_showcase_remove: takes an entry out of the showcase and deletes its copy (for a quiz set
-- with several quizzes, that removes all of them). Admins only. Returns how many entries went.
create or replace function public.kiko_showcase_remove(p_slug text) returns integer
language plpgsql security definer set search_path = '' as $$
declare
  v_item public.showcase;
  v_removed integer;
begin
  if auth.uid() is null or not public.is_admin() then
    raise exception using errcode = 'PT403', detail = 'not_allowed', message = 'Only an admin can change the showcase.';
  end if;
  select * into v_item from public.showcase s where s.slug = p_slug;
  if not found then
    raise exception using errcode = 'PT404', detail = 'not_found', message = 'That isn''t in the showcase.';
  end if;
  select count(*) into v_removed from public.showcase s where s.source_id = v_item.source_id;
  if v_item.kind = 'question_set' then
    delete from public.question_sets s where s.id = v_item.question_set_id;
  else
    -- The copy (quiz set or tour) and, by cascade, its games, players and showcase entries.
    delete from public.quiz_sets s where s.id = (select g.quiz_set_id from public.games g where g.id = v_item.game_id);
    delete from public.tours t where t.id = (select g.tour_id from public.games g where g.id = v_item.game_id);
  end if;
  delete from public.showcase s where s.source_id = v_item.source_id;
  return v_removed;
end;
$$;

-- ===========================================================================
-- Reading (anyone, no sign-in)
-- ===========================================================================

-- One entry as JSON, with what the link opens: a game code or a question set's share code.
create or replace function public.kiko_showcase_json(s public.showcase) returns jsonb
language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'slug', s.slug, 'kind', s.kind, 'title', s.title, 'summary', s.summary, 'level', s.level, 'size', s.size,
    'added_at', s.added_at,
    'code', (select g.code from public.games g where g.id = s.game_id),
    'share_code', (select q.share_code from public.question_sets q where q.id = s.question_set_id)
  );
$$;

create or replace function public.showcase_list() returns jsonb
language sql stable security definer set search_path = '' as $$
  select coalesce(jsonb_agg(public.kiko_showcase_json(s) order by s.added_at desc), '[]') from public.showcase s;
$$;

create or replace function public.showcase_item(p_slug text) returns jsonb
language sql stable security definer set search_path = '' as $$
  select public.kiko_showcase_json(s) from public.showcase s where s.slug = lower(btrim(p_slug));
$$;

-- The showcase entry for a game code (the play page shows "Share it" for these), or null.
create or replace function public.showcase_for_game(p_code text) returns text
language sql stable security definer set search_path = '' as $$
  select s.slug from public.showcase s join public.games g on g.id = s.game_id where g.code = upper(btrim(p_code));
$$;

-- ===========================================================================
-- Joining a showcase game: no player limit, a number instead of "name taken", old players go.
-- ===========================================================================

create or replace function public.play_join(p_code text, p_name text, p_secret text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  GAME_PLAYERS_MAX constant integer := 300;
  GAME_JOINS_PER_MINUTE constant integer := 60;
  SHOWCASE_PLAYER_DAYS constant integer := 30;
  v_game public.games := public.kiko_open_game(p_code);
  v_name text := regexp_replace(trim(coalesce(p_name, '')), '\s+', ' ', 'g');
  v_try text;
  v_id uuid;
  n integer := 1;
begin
  if v_game.id is null then
    raise exception using errcode = 'PT404', message = 'There''s no open game with that code.', detail = 'not_found';
  end if;
  if v_game.locked then
    raise exception using errcode = 'PT422', message = 'The teacher has stopped new players joining this game.', detail = 'rule_broken';
  end if;
  if char_length(v_name) < 1 or char_length(v_name) > 40 then
    raise exception using errcode = 'PT422', message = 'Please type a name (up to 40 letters).', detail = 'invalid_body';
  end if;
  if char_length(coalesce(p_secret, '')) < 32 then
    raise exception using errcode = 'PT422', message = 'That secret is too short.', detail = 'invalid_body';
  end if;
  -- One join at a time per game, so the counts below hold.
  perform pg_advisory_xact_lock(hashtextextended('play_join:' || v_game.id::text, 0));
  if v_game.showcase then
    delete from public.players p where p.game_id = v_game.id and p.joined_at < now() - make_interval(days => SHOWCASE_PLAYER_DAYS);
  elsif (select count(*) from public.players p where p.game_id = v_game.id) >= GAME_PLAYERS_MAX then
    raise exception using errcode = 'PT422', message = 'This game is full.', detail = 'too_many_items';
  end if;
  if (select count(*) from public.players p where p.game_id = v_game.id and p.joined_at > now() - interval '1 minute') >= GAME_JOINS_PER_MINUTE then
    raise exception using errcode = 'PT422', message = 'Lots of people are joining right now. Please wait a minute and try again.', detail = 'rate_limited';
  end if;
  v_try := v_name;
  if v_game.showcase then
    while exists (select 1 from public.players p where p.game_id = v_game.id and lower(p.name) = lower(v_try)) loop
      n := n + 1;
      v_try := left(v_name, 40 - char_length(' ' || n)) || ' ' || n;
    end loop;
  end if;
  insert into public.players (game_id, name, secret_hash)
  values (v_game.id, v_try, encode(sha256(convert_to(p_secret, 'UTF8')), 'hex'))
  returning id into v_id;
  return v_id;
exception when unique_violation then
  raise exception using errcode = 'PT409',
    message = 'Someone in this game already has that name. Add your family name''s first letter, e.g. "Mai T."',
    detail = 'name_taken';
end;
$$;

-- ===========================================================================
-- Who may call what
-- ===========================================================================

do $$
declare
  f text;
begin
  foreach f in array array['kiko_showcase_slug(text)', 'kiko_showcase_game(uuid, text, uuid, integer, text)',
                           'kiko_showcase_json(public.showcase)'] loop
    execute format('revoke all on function public.%s from public, anon, authenticated', f);
  end loop;
  foreach f in array array['kiko_showcase_add(text, uuid)', 'kiko_showcase_remove(text)'] loop
    execute format('revoke all on function public.%s from public, anon', f);
    execute format('grant execute on function public.%s to authenticated', f);
  end loop;
  foreach f in array array['showcase_list()', 'showcase_item(text)', 'showcase_for_game(text)', 'play_join(text, text, text)'] loop
    execute format('revoke all on function public.%s from public', f);
    execute format('grant execute on function public.%s to anon, authenticated', f);
  end loop;
end $$;
