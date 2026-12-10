-- Kiko server: the web player (/play/quiz/{code} and /play/tour/{code}).
--
-- A teacher STARTS A GAME from a quiz (one quiz of a set) or a tour and gets a short code. Players
-- open the play page, type a name and play. Players have no account: joining gives them a random
-- secret (kept in an HttpOnly cookie by the server); this database keeps only its SHA-256 hash, and
-- every player action is a SECURITY DEFINER function below that checks that secret. Players can
-- never read the tables directly, never see a quiz's answers before they answer, and never see a
-- tour's backup code words. Teachers read their own games' results through RLS.
-- Safe to run twice.

-- ===========================================================================
-- Tables
-- ===========================================================================

-- A short code that is easy to read aloud and type: no 0/O, 1/I/L.
create or replace function public.kiko_new_game_code() returns text
language sql volatile set search_path = '' as $$
  select string_agg(substr('ABCDEFGHJKMNPQRSTUVWXYZ23456789', 1 + floor(random() * 31)::integer, 1), '')
  from generate_series(1, 6);
$$;

create table if not exists public.games (
  id uuid primary key default gen_random_uuid(),
  code text not null unique default public.kiko_new_game_code() check (code ~ '^[A-Z2-9]{6}$'),
  host_id uuid not null default auth.uid() references auth.users (id) on delete cascade,
  kind text not null check (kind in ('quiz', 'tour')),
  quiz_set_id uuid references public.quiz_sets (id) on delete cascade,
  quiz integer, -- which quiz of the set
  tour_id uuid references public.tours (id) on delete cascade,
  title text not null check (char_length(title) between 1 and 120),
  created_at timestamptz not null default now(),
  closes_at timestamptz not null default now() + interval '1 day',
  check (
    (kind = 'quiz' and quiz_set_id is not null and quiz is not null and tour_id is null)
    or (kind = 'tour' and tour_id is not null and quiz_set_id is null and quiz is null)
  )
);
create index if not exists games_host_idx on public.games (host_id, created_at desc);

create table if not exists public.players (
  id uuid primary key default gen_random_uuid(),
  game_id uuid not null references public.games (id) on delete cascade,
  name text not null check (char_length(name) between 1 and 40),
  secret_hash text not null check (secret_hash ~ '^[0-9a-f]{64}$'),
  joined_at timestamptz not null default now()
);
create unique index if not exists players_name_idx on public.players (game_id, lower(name));

create table if not exists public.quiz_answers (
  player_id uuid not null references public.players (id) on delete cascade,
  question_id uuid not null references public.quiz_questions (id) on delete cascade,
  choice integer not null check (choice between 0 and 3),
  correct boolean not null,
  points integer not null default 0,
  answered_at timestamptz not null default now(),
  primary key (player_id, question_id) -- one answer per question: the first one counts
);

-- A stop a player (a group) has reached: by GPS, or with the code word written at the place.
create table if not exists public.tour_visits (
  player_id uuid not null references public.players (id) on delete cascade,
  stop_id text not null,
  how text not null check (how in ('place', 'code')),
  visited_at timestamptz not null default now(),
  primary key (player_id, stop_id)
);

create table if not exists public.tour_answers (
  player_id uuid not null references public.players (id) on delete cascade,
  stop_id text not null,
  task_id text not null,
  answer text not null check (char_length(answer) between 1 and 2000),
  updated_at timestamptz not null default now(),
  primary key (player_id, stop_id, task_id)
);

-- ===========================================================================
-- Row-level security: teachers read (and close or delete) their own games; players use the
-- functions below only.
-- ===========================================================================

alter table public.games enable row level security;
alter table public.players enable row level security;
alter table public.quiz_answers enable row level security;
alter table public.tour_visits enable row level security;
alter table public.tour_answers enable row level security;

drop policy if exists "Teachers manage their own games" on public.games;
create policy "Teachers manage their own games" on public.games to authenticated
  using (host_id = (select auth.uid()) and (select public.is_teacher()))
  with check (host_id = (select auth.uid()) and (select public.is_teacher()));

drop policy if exists "Teachers read their games' players" on public.players;
create policy "Teachers read their games' players" on public.players for select to authenticated
  using (exists (select 1 from public.games g where g.id = players.game_id and g.host_id = (select auth.uid())));

drop policy if exists "Teachers read their games' quiz answers" on public.quiz_answers;
create policy "Teachers read their games' quiz answers" on public.quiz_answers for select to authenticated
  using (exists (
    select 1 from public.players p join public.games g on g.id = p.game_id
    where p.id = quiz_answers.player_id and g.host_id = (select auth.uid())
  ));

drop policy if exists "Teachers read their games' visits" on public.tour_visits;
create policy "Teachers read their games' visits" on public.tour_visits for select to authenticated
  using (exists (
    select 1 from public.players p join public.games g on g.id = p.game_id
    where p.id = tour_visits.player_id and g.host_id = (select auth.uid())
  ));

drop policy if exists "Teachers read their games' tour answers" on public.tour_answers;
create policy "Teachers read their games' tour answers" on public.tour_answers for select to authenticated
  using (exists (
    select 1 from public.players p join public.games g on g.id = p.game_id
    where p.id = tour_answers.player_id and g.host_id = (select auth.uid())
  ));

revoke all on public.games, public.players, public.quiz_answers, public.tour_visits, public.tour_answers from anon;
grant select, insert, update, delete on public.games to authenticated;
grant select on public.players, public.quiz_answers, public.tour_visits, public.tour_answers to authenticated;

-- ===========================================================================
-- Starting a game (teachers, through the server)
-- ===========================================================================

-- kiko_start_game: a new game for one of the teacher's quizzes or tours (RLS makes sure it is
-- theirs). p_hours: how long the code works. Returns the game row.
create or replace function public.kiko_start_game(p_kind text, p_id uuid, p_quiz integer, p_hours integer)
returns public.games language plpgsql set search_path = '' as $$
declare
  v_title text;
  v_game public.games;
begin
  if p_hours is null or p_hours < 1 or p_hours > 24 * 14 then
    raise exception using errcode = 'PT422', message = 'A game can stay open for 1 hour to 14 days.', detail = 'invalid_body';
  end if;
  if p_kind = 'quiz' then
    select s.name || ': Quiz ' || p_quiz into v_title from public.quiz_sets s where s.id = p_id;
    if v_title is null then
      raise exception using errcode = 'PT404', message = 'I couldn''t find that quiz set in your account.', detail = 'not_found';
    end if;
    if not exists (select 1 from public.quiz_questions q where q.set_id = p_id and q.quiz = p_quiz) then
      raise exception using errcode = 'PT404', message = format('Quiz %s of that set has no questions.', p_quiz), detail = 'not_found';
    end if;
  elsif p_kind = 'tour' then
    select t.title into v_title from public.tours t where t.id = p_id;
    if v_title is null then
      raise exception using errcode = 'PT404', message = 'I couldn''t find that tour in your account.', detail = 'not_found';
    end if;
  else
    raise exception using errcode = 'PT422', message = 'A game is a "quiz" or a "tour".', detail = 'invalid_body';
  end if;
  -- A new code until it is free (6 characters from 31: a clash is very rare).
  for i in 1..5 loop
    begin
      insert into public.games (kind, quiz_set_id, quiz, tour_id, title, closes_at)
      values (
        p_kind,
        case when p_kind = 'quiz' then p_id end,
        case when p_kind = 'quiz' then p_quiz end,
        case when p_kind = 'tour' then p_id end,
        left(v_title, 120),
        now() + make_interval(hours => p_hours)
      )
      returning * into v_game;
      return v_game;
    exception when unique_violation then
      null;
    end;
  end loop;
  raise exception 'no free game code';
end;
$$;

-- ===========================================================================
-- Playing (anyone with the code: the "anon" role through the server, no sign-in)
-- ===========================================================================

-- The open game with this code, or null.
create or replace function public.kiko_open_game(p_code text) returns public.games
language sql stable security definer set search_path = '' as $$
  select g.* from public.games g where g.code = upper(trim(p_code)) and g.closes_at > now();
$$;

-- The player, if this secret is theirs and their game is still open; else an error.
create or replace function public.kiko_player(p_player_id uuid, p_secret text) returns public.players
language plpgsql stable security definer set search_path = '' as $$
declare
  v_player public.players;
begin
  select p.* into v_player from public.players p
  join public.games g on g.id = p.game_id
  where p.id = p_player_id
    and p.secret_hash = encode(sha256(convert_to(coalesce(p_secret, ''), 'UTF8')), 'hex')
    and g.closes_at > now();
  if not found then
    raise exception using errcode = 'PT401', message = 'Please join the game again.', detail = 'not_signed_in';
  end if;
  return v_player;
end;
$$;

-- What a player may see about a game before joining: the title and, for a tour, its places
-- (never the code words or the tasks; tasks show once a stop is reached).
create or replace function public.play_game(p_code text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare
  v_game public.games := public.kiko_open_game(p_code);
  v_tour public.tours;
begin
  if v_game.id is null then
    return null;
  end if;
  if v_game.kind = 'quiz' then
    return jsonb_build_object(
      'code', v_game.code, 'kind', 'quiz', 'title', v_game.title, 'closes_at', v_game.closes_at,
      'question_count', (select count(*) from public.quiz_questions q where q.set_id = v_game.quiz_set_id and q.quiz = v_game.quiz)
    );
  end if;
  select * into v_tour from public.tours t where t.id = v_game.tour_id;
  return jsonb_build_object(
    'code', v_game.code, 'kind', 'tour', 'title', v_game.title, 'closes_at', v_game.closes_at,
    'description', v_tour.description, 'level', v_tour.level, 'aim', v_tour.aim,
    'meeting_point', v_tour.meeting_point,
    'stops', coalesce((
      select jsonb_agg(jsonb_build_object(
        'id', s -> 'id', 'name', s -> 'name', 'area', s -> 'area', 'clue', s -> 'clue',
        'at', s -> 'at', 'radiusM', s -> 'radiusM', 'task_count', jsonb_array_length(coalesce(s -> 'tasks', '[]'))
      ) order by n)
      from jsonb_array_elements(v_tour.stops) with ordinality as e(s, n)
    ), '[]')
  );
end;
$$;

-- Join a game. The server makes the secret and keeps it in the player's cookie.
create or replace function public.play_join(p_code text, p_name text, p_secret text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  v_game public.games := public.kiko_open_game(p_code);
  v_name text := regexp_replace(trim(coalesce(p_name, '')), '\s+', ' ', 'g');
  v_id uuid;
begin
  if v_game.id is null then
    raise exception using errcode = 'PT404', message = 'There''s no open game with that code.', detail = 'not_found';
  end if;
  if char_length(v_name) < 1 or char_length(v_name) > 40 then
    raise exception using errcode = 'PT422', message = 'Please type a name (up to 40 letters).', detail = 'invalid_body';
  end if;
  if char_length(coalesce(p_secret, '')) < 32 then
    raise exception using errcode = 'PT422', message = 'That secret is too short.', detail = 'invalid_body';
  end if;
  if (select count(*) from public.players p where p.game_id = v_game.id) >= 300 then
    raise exception using errcode = 'PT422', message = 'This game is full.', detail = 'too_many_items';
  end if;
  insert into public.players (game_id, name, secret_hash)
  values (v_game.id, v_name, encode(sha256(convert_to(p_secret, 'UTF8')), 'hex'))
  returning id into v_id;
  return v_id;
exception when unique_violation then
  raise exception using errcode = 'PT409',
    message = 'Someone in this game already has that name. Add your family name''s first letter, e.g. "Mai T."',
    detail = 'name_taken';
end;
$$;

-- The quiz's questions WITHOUT their answers, plus what this player has answered so far.
create or replace function public.play_quiz(p_player_id uuid, p_secret text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  if v_game.kind <> 'quiz' then
    raise exception using errcode = 'PT422', message = 'This game is a tour.', detail = 'invalid_body';
  end if;
  return jsonb_build_object(
    'title', v_game.title,
    'name', v_player.name,
    'questions', coalesce((
      select jsonb_agg(jsonb_build_object(
        'id', q.id, 'kind', q.kind, 'prompt', q.prompt, 'options', to_jsonb(q.options), 'level', q.level,
        'answered', a.choice is not null, 'choice', a.choice, 'correct', a.correct,
        'answer', case when a.choice is not null then q.answer end,
        'why', case when a.choice is not null then q.why end
      ) order by q.position)
      from public.quiz_questions q
      left join public.quiz_answers a on a.question_id = q.id and a.player_id = v_player.id
      where q.set_id = v_game.quiz_set_id and q.quiz = v_game.quiz
    ), '[]'),
    'score', coalesce((select sum(a.points) from public.quiz_answers a where a.player_id = v_player.id), 0)
  );
end;
$$;

-- Answer one question (the first answer counts). Returns whether it was right, the right
-- answer, the "why" line and the player's score.
create or replace function public.play_answer_quiz(p_player_id uuid, p_secret text, p_question_id uuid, p_choice integer)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_q public.quiz_questions;
  v_a public.quiz_answers;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  select * into v_q from public.quiz_questions q
  where q.id = p_question_id and q.set_id = v_game.quiz_set_id and q.quiz = v_game.quiz;
  if not found then
    raise exception using errcode = 'PT404', message = 'That question isn''t in this quiz.', detail = 'not_found';
  end if;
  if p_choice is null or p_choice < 0 or p_choice >= cardinality(v_q.options) then
    raise exception using errcode = 'PT422', message = 'Please choose one of the answers.', detail = 'invalid_body';
  end if;
  insert into public.quiz_answers (player_id, question_id, choice, correct, points)
  values (v_player.id, v_q.id, p_choice, p_choice = v_q.answer, case when p_choice = v_q.answer then 100 else 0 end)
  on conflict (player_id, question_id) do nothing;
  select * into v_a from public.quiz_answers a where a.player_id = v_player.id and a.question_id = v_q.id;
  return jsonb_build_object(
    'choice', v_a.choice, 'correct', v_a.correct, 'answer', v_q.answer, 'why', v_q.why,
    'score', (select sum(a.points) from public.quiz_answers a where a.player_id = v_player.id)
  );
end;
$$;

-- The top of the game's ranking (names and scores only), for the end of a quiz.
create or replace function public.play_ranking(p_player_id uuid, p_secret text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
begin
  return coalesce((
    select jsonb_agg(jsonb_build_object('name', r.name, 'score', r.score, 'me', r.id = v_player.id) order by r.score desc, r.joined_at)
    from (
      select p.id, p.name, p.joined_at, coalesce(sum(a.points), 0) as score
      from public.players p left join public.quiz_answers a on a.player_id = p.id
      where p.game_id = v_player.game_id
      group by p.id
      order by score desc, p.joined_at
      limit 10
    ) r
  ), '[]');
end;
$$;

-- A tour player's progress: the stops they have reached (with their tasks) and their answers.
create or replace function public.play_tour(p_player_id uuid, p_secret text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_tour public.tours;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  if v_game.kind <> 'tour' then
    raise exception using errcode = 'PT422', message = 'This game is a quiz.', detail = 'invalid_body';
  end if;
  select * into v_tour from public.tours t where t.id = v_game.tour_id;
  return jsonb_build_object(
    'name', v_player.name,
    'reached', coalesce((
      select jsonb_object_agg(v.stop_id, jsonb_build_object(
        'tasks', coalesce((select s -> 'tasks' from jsonb_array_elements(v_tour.stops) s where s ->> 'id' = v.stop_id), '[]'),
        'answers', coalesce((
          select jsonb_object_agg(ta.task_id, ta.answer) from public.tour_answers ta
          where ta.player_id = v_player.id and ta.stop_id = v.stop_id
        ), '{}')
      ))
      from public.tour_visits v where v.player_id = v_player.id
    ), '{}')
  );
end;
$$;

-- Reach a stop: by being within its radius (the phone's GPS position) or by typing the code
-- word written at the place. Returns the stop's tasks.
create or replace function public.play_reach_stop(
  p_player_id uuid, p_secret text, p_stop_id text, p_lat double precision, p_lng double precision, p_code_word text
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_stop jsonb;
  v_how text;
  v_metres double precision;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  select s into v_stop from public.tours t, jsonb_array_elements(t.stops) s
  where t.id = v_game.tour_id and s ->> 'id' = p_stop_id;
  if v_stop is null then
    raise exception using errcode = 'PT404', message = 'That stop isn''t on this tour.', detail = 'not_found';
  end if;
  if exists (select 1 from public.tour_visits v where v.player_id = v_player.id and v.stop_id = p_stop_id) then
    return v_stop -> 'tasks';
  end if;
  if p_lat is not null and p_lng is not null then
    -- Distance on a sphere (haversine), in metres.
    v_metres := 2 * 6371000 * asin(sqrt(
      power(sin(radians(((v_stop -> 'at' ->> 'lat')::double precision - p_lat) / 2)), 2)
      + cos(radians(p_lat)) * cos(radians((v_stop -> 'at' ->> 'lat')::double precision))
        * power(sin(radians(((v_stop -> 'at' ->> 'lng')::double precision - p_lng) / 2)), 2)
    ));
    if v_metres <= coalesce((v_stop ->> 'radiusM')::double precision, 40) then
      v_how := 'place';
    end if;
  end if;
  if v_how is null and coalesce(v_stop ->> 'backupCode', '') <> ''
     and lower(trim(coalesce(p_code_word, ''))) = v_stop ->> 'backupCode' then
    v_how := 'code';
  end if;
  if v_how is null then
    if p_code_word is not null then
      raise exception using errcode = 'PT422', message = 'That isn''t the code word. Look for it on a sign at the place.', detail = 'wrong_code';
    end if;
    raise exception using errcode = 'PT422',
      message = format('You aren''t there yet (about %s m away).', round(coalesce(v_metres, 0))), detail = 'not_there_yet';
  end if;
  insert into public.tour_visits (player_id, stop_id, how) values (v_player.id, p_stop_id, v_how)
  on conflict do nothing;
  return v_stop -> 'tasks';
end;
$$;

-- Save (or change) a written answer to a task at a stop the player has reached.
create or replace function public.play_answer_task(p_player_id uuid, p_secret text, p_stop_id text, p_task_id text, p_answer text)
returns void language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  if not exists (select 1 from public.tour_visits v where v.player_id = v_player.id and v.stop_id = p_stop_id) then
    raise exception using errcode = 'PT403', message = 'Reach this stop first.', detail = 'not_allowed';
  end if;
  if not exists (
    select 1 from public.tours t, jsonb_array_elements(t.stops) s, jsonb_array_elements(s -> 'tasks') k
    where t.id = v_game.tour_id and s ->> 'id' = p_stop_id and k ->> 'id' = p_task_id
  ) then
    raise exception using errcode = 'PT404', message = 'That task isn''t at this stop.', detail = 'not_found';
  end if;
  if char_length(trim(coalesce(p_answer, ''))) not between 1 and 2000 then
    raise exception using errcode = 'PT422', message = 'Please write an answer (up to 2,000 characters).', detail = 'invalid_body';
  end if;
  insert into public.tour_answers (player_id, stop_id, task_id, answer) values (v_player.id, p_stop_id, p_task_id, trim(p_answer))
  on conflict (player_id, stop_id, task_id) do update set answer = excluded.answer, updated_at = now();
end;
$$;

-- ===========================================================================
-- Who may call what
-- ===========================================================================

do $$
declare
  f text;
begin
  execute 'revoke all on function public.kiko_new_game_code() from public, anon';
  execute 'grant execute on function public.kiko_new_game_code() to authenticated';
  foreach f in array array['kiko_open_game(text)', 'kiko_player(uuid, text)'] loop
    execute format('revoke all on function public.%s from public, anon, authenticated', f);
  end loop;
  execute 'revoke all on function public.kiko_start_game(text, uuid, integer, integer) from public, anon';
  execute 'grant execute on function public.kiko_start_game(text, uuid, integer, integer) to authenticated';
  foreach f in array array[
    'play_game(text)', 'play_join(text, text, text)', 'play_quiz(uuid, text)',
    'play_answer_quiz(uuid, text, uuid, integer)', 'play_ranking(uuid, text)', 'play_tour(uuid, text)',
    'play_reach_stop(uuid, text, text, double precision, double precision, text)',
    'play_answer_task(uuid, text, text, text, text)'
  ] loop
    execute format('revoke all on function public.%s from public', f);
    execute format('grant execute on function public.%s to anon, authenticated', f);
  end loop;
end $$;
