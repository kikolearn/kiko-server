-- Kiko server: live quizzes (everyone on the same question, like a classroom quiz show).
--
-- A teacher starts a quiz game as "live". Players join and wait. The teacher taps Start; every
-- phone shows question 1 with the same clock. A question closes when every player has answered
-- or the time is up; then every phone shows the right answer, the player's place ("2nd of 6") and
-- the top 5. After REVEAL_SECONDS the next question opens by itself (or when the teacher taps
-- Next, if they switched "moves on by itself" off). The teacher can also Skip and Pause.
--
-- Nothing runs in the background: whoever looks next (a phone or the teacher's screen) moves the
-- game on when it is due (kiko_live_tick). It only takes a row lock when something changes, so
-- phones checking every couple of seconds cost reads, not writes.
--
-- Points (live games only; own-pace games keep 100 a right answer): a right answer gets
-- MIN_POINTS to MAX_POINTS (faster = more), plus STREAK_BONUS for each right answer in a row
-- before it (up to STREAK_BONUS_MAX). The same rules as Kiko Learning's classroom quiz.
-- Safe to run twice.

-- ===========================================================================
-- Settings
-- ===========================================================================

create or replace function public.kiko_live_rules() returns jsonb
language sql immutable set search_path = '' as $$
  select jsonb_build_object(
    'reveal_seconds', 8,      -- how long the answer + top 5 show before the next question
    'max_points', 1000,       -- a right answer straight away
    'min_points', 500,        -- a right answer at the last second
    'streak_bonus', 100,      -- for each right answer in a row before this one
    'streak_bonus_max', 500,
    'top_shown', 5            -- names in the ranking between questions
  );
$$;

-- ===========================================================================
-- Tables
-- ===========================================================================

alter table public.games add column if not exists live boolean not null default false;
alter table public.games add column if not exists question_seconds integer not null default 20;
-- Where a live game is: 0 = waiting room, 1..N = that question, N + 1 = finished.
alter table public.games add column if not exists live_question integer not null default 0;
-- While a question is open: when its time is up (null while paused).
alter table public.games add column if not exists live_ends_at timestamptz;
-- While a question is paused: how many milliseconds were left.
alter table public.games add column if not exists live_left_ms integer;
-- When the current question closed and its answer showed (null while it is open).
alter table public.games add column if not exists live_revealed_at timestamptz;
alter table public.games add column if not exists live_paused boolean not null default false;
-- false = the teacher taps Next after each answer.
alter table public.games add column if not exists live_auto boolean not null default true;

do $$
begin
  if not exists (select 1 from pg_constraint where conname = 'games_question_seconds') then
    alter table public.games add constraint games_question_seconds check (question_seconds between 5 and 120);
  end if;
  if not exists (select 1 from pg_constraint where conname = 'games_live_is_a_quiz') then
    alter table public.games add constraint games_live_is_a_quiz check (not live or kind = 'quiz');
  end if;
end $$;

-- Teachers choose live + seconds when starting; the live_* state changes only through the
-- functions below (no update grant on those columns).
grant insert (kind, quiz_set_id, quiz, tour_id, title, closes_at, live, question_seconds) on public.games to authenticated;

-- ===========================================================================
-- Helpers (not callable from outside)
-- ===========================================================================

-- The game's questions in play order (1, 2, 3 ...).
create or replace function public.kiko_live_questions(p_game public.games)
returns table (n integer, id uuid, kind text, prompt text, options text[], answer integer, why text, level text)
language sql stable security definer set search_path = '' as $$
  select (row_number() over (order by q.position, q.id))::integer, q.id, q.kind, q.prompt, q.options, q.answer, q.why, q.level
  from public.quiz_questions q
  where q.set_id = p_game.quiz_set_id and q.quiz = p_game.quiz;
$$;

create or replace function public.kiko_live_question_count(p_game public.games) returns integer
language sql stable security definer set search_path = '' as $$
  select count(*)::integer from public.quiz_questions q where q.set_id = p_game.quiz_set_id and q.quiz = p_game.quiz;
$$;

-- How many players have answered the current question, and how many players there are.
create or replace function public.kiko_live_answered(p_game public.games, out answered integer, out players integer)
language sql stable security definer set search_path = '' as $$
  select
    (select count(*)::integer from public.quiz_answers a
       join public.players p on p.id = a.player_id
      where p.game_id = p_game.id
        and a.question_id = (select q.id from public.kiko_live_questions(p_game) q where q.n = p_game.live_question)),
    (select count(*)::integer from public.players p where p.game_id = p_game.id);
$$;

-- What is due now: 'reveal' (close the question), 'next' (open the next one) or null.
create or replace function public.kiko_live_due(p_game public.games) returns text
language plpgsql stable security definer set search_path = '' as $$
declare
  v_count record;
begin
  if not p_game.live or p_game.live_question < 1 or p_game.live_question > public.kiko_live_question_count(p_game) or p_game.live_paused then
    return null;
  end if;
  if p_game.live_revealed_at is null then
    if p_game.live_ends_at is not null and now() >= p_game.live_ends_at then
      return 'reveal';
    end if;
    select * into v_count from public.kiko_live_answered(p_game);
    if v_count.players > 0 and v_count.answered >= v_count.players then
      return 'reveal';
    end if;
    return null;
  end if;
  if p_game.live_auto and now() >= p_game.live_revealed_at + make_interval(secs => (public.kiko_live_rules() ->> 'reveal_seconds')::integer) then
    return 'next';
  end if;
  return null;
end;
$$;

-- Does one step (p_step: 'reveal' or 'next') to a game row the caller has locked. Returns the row.
create or replace function public.kiko_live_step(p_game public.games, p_step text) returns public.games
language plpgsql security definer set search_path = '' as $$
declare
  v_game public.games;
  v_next integer := p_game.live_question + 1;
begin
  if p_step = 'reveal' then
    update public.games g set live_revealed_at = now(), live_ends_at = null, live_left_ms = null, live_paused = false
    where g.id = p_game.id returning * into v_game;
  elsif v_next > public.kiko_live_question_count(p_game) then
    update public.games g set live_question = v_next, live_ends_at = null, live_left_ms = null, live_revealed_at = null, live_paused = false
    where g.id = p_game.id returning * into v_game;
  else
    update public.games g set live_question = v_next, live_ends_at = now() + make_interval(secs => g.question_seconds),
      live_left_ms = null, live_revealed_at = null, live_paused = false
    where g.id = p_game.id returning * into v_game;
  end if;
  return v_game;
end;
$$;

-- Moves a live game on if something is due, and returns it as it is now.
create or replace function public.kiko_live_tick(p_game_id uuid) returns public.games
language plpgsql security definer set search_path = '' as $$
declare
  v_game public.games;
  v_due text;
begin
  select * into v_game from public.games g where g.id = p_game_id;
  if v_game.id is null or public.kiko_live_due(v_game) is null then
    return v_game; -- nothing to do: no lock, no write
  end if;
  select * into v_game from public.games g where g.id = p_game_id for update;
  v_due := public.kiko_live_due(v_game); -- again: someone else may have just done it
  if v_due is not null then
    v_game := public.kiko_live_step(v_game, v_due);
  end if;
  return v_game;
end;
$$;

-- The stage a phone or the board shows: lobby, question, answer or end.
create or replace function public.kiko_live_stage(p_game public.games) returns text
language sql stable security definer set search_path = '' as $$
  select case
    when p_game.live_question < 1 then 'lobby'
    when p_game.live_question > public.kiko_live_question_count(p_game) then 'end'
    when p_game.live_revealed_at is null then 'question'
    else 'answer' end;
$$;

-- Everyone's place in a game: score, place (1 = first; ties share a place). While a question is
-- open its points don't count yet, so a score can't give away who was right.
create or replace function public.kiko_live_ranking(p_game public.games)
returns table (id uuid, name text, score integer, place integer, joined_at timestamptz)
language sql stable security definer set search_path = '' as $$
  select r.id, r.name, r.score, (rank() over (order by r.score desc))::integer, r.joined_at
  from (
    select p.id, p.name, p.joined_at, coalesce(sum(a.points), 0)::integer as score
    from public.players p left join public.quiz_answers a on a.player_id = p.id
      and (public.kiko_live_stage(p_game) <> 'question'
           or a.question_id is distinct from (select q.id from public.kiko_live_questions(p_game) q where q.n = p_game.live_question))
    where p.game_id = p_game.id
    group by p.id
  ) r
  order by r.score desc, r.joined_at;
$$;

-- Milliseconds left on the clock (question: until it closes; answer: until the next question).
create or replace function public.kiko_live_ms_left(p_game public.games) returns integer
language sql stable security definer set search_path = '' as $$
  select case
    when p_game.live_paused and p_game.live_revealed_at is null then coalesce(p_game.live_left_ms, 0)
    when p_game.live_revealed_at is null and p_game.live_ends_at is not null then
      greatest(0, (extract(epoch from (p_game.live_ends_at - now())) * 1000)::integer)
    when p_game.live_revealed_at is not null and p_game.live_auto and not p_game.live_paused then
      greatest(0, (extract(epoch from (p_game.live_revealed_at
        + make_interval(secs => (public.kiko_live_rules() ->> 'reveal_seconds')::integer) - now())) * 1000)::integer)
    else 0 end;
$$;

-- The parts every view shares: where the game is, the clock, the top of the ranking.
create or replace function public.kiko_live_common(p_game public.games) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare
  v_stage text := public.kiko_live_stage(p_game);
  v_count record;
  v_q record;
begin
  select * into v_count from public.kiko_live_answered(p_game);
  select * into v_q from public.kiko_live_questions(p_game) q where q.n = p_game.live_question;
  return jsonb_build_object(
    'stage', v_stage,
    'number', p_game.live_question,
    'total', public.kiko_live_question_count(p_game),
    'seconds', p_game.question_seconds,
    'ms_left', public.kiko_live_ms_left(p_game),
    'paused', p_game.live_paused,
    'auto', p_game.live_auto,
    'answered', case when v_stage in ('question', 'answer') then v_count.answered else 0 end,
    'players', v_count.players,
    'question', case when v_stage in ('question', 'answer') then jsonb_build_object(
      'id', v_q.id, 'kind', v_q.kind, 'prompt', v_q.prompt, 'options', to_jsonb(v_q.options), 'level', v_q.level,
      'answer', case when v_stage = 'answer' then v_q.answer end,
      'why', case when v_stage = 'answer' then v_q.why end,
      -- How many chose each option (only once the question has closed).
      'counts', case when v_stage = 'answer' then (
        select jsonb_agg((select count(*) from public.quiz_answers a join public.players p on p.id = a.player_id
                          where p.game_id = p_game.id and a.question_id = v_q.id and a.choice = i - 1) order by i)
        from generate_series(1, cardinality(v_q.options)) i) end
    ) end,
    'top', coalesce((
      select jsonb_agg(jsonb_build_object('id', r.id, 'name', r.name, 'score', r.score, 'place', r.place) order by r.score desc, r.joined_at)
      from (select * from public.kiko_live_ranking(p_game)
            limit case when v_stage = 'end' then 300 else (public.kiko_live_rules() ->> 'top_shown')::integer end) r
    ), '[]')
  );
end;
$$;

-- ===========================================================================
-- Starting a game: live or own pace
-- ===========================================================================

drop function if exists public.kiko_start_game(text, uuid, integer, integer);

create or replace function public.kiko_start_game(p_kind text, p_id uuid, p_quiz integer, p_hours integer,
  p_live boolean default false, p_seconds integer default 20)
returns public.games language plpgsql set search_path = '' as $$
declare
  v_title text;
  v_game public.games;
begin
  if p_hours is null or p_hours < 1 or p_hours > 24 * 14 then
    raise exception using errcode = 'PT422', message = 'A game can stay open for 1 hour to 14 days.', detail = 'invalid_body';
  end if;
  if coalesce(p_live, false) and p_kind <> 'quiz' then
    raise exception using errcode = 'PT422', message = 'Only a quiz can be played live; a tour is always at each group''s own pace.', detail = 'invalid_body';
  end if;
  if p_seconds is null or p_seconds < 5 or p_seconds > 120 then
    raise exception using errcode = 'PT422', message = 'A question can have 5 to 120 seconds.', detail = 'invalid_body';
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
  for i in 1..5 loop
    begin
      insert into public.games (kind, quiz_set_id, quiz, tour_id, title, closes_at, live, question_seconds)
      values (
        p_kind,
        case when p_kind = 'quiz' then p_id end,
        case when p_kind = 'quiz' then p_quiz end,
        case when p_kind = 'tour' then p_id end,
        left(v_title, 120),
        now() + make_interval(hours => p_hours),
        coalesce(p_live, false),
        p_seconds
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
-- The teacher's screen
-- ===========================================================================

-- The teacher's own live game with this code (else an error).
create or replace function public.kiko_live_own_game(p_code text) returns public.games
language plpgsql stable security definer set search_path = '' as $$
declare
  v_game public.games;
begin
  select * into v_game from public.games g
  where g.code = upper(btrim(p_code)) and g.host_id = auth.uid() and g.live;
  if v_game.id is null or not public.is_teacher() then
    raise exception using errcode = 'PT404', message = 'I couldn''t find that live quiz in your account.', detail = 'not_found';
  end if;
  return v_game;
end;
$$;

-- What the teacher's screen shows: everything players see, plus who has answered.
create or replace function public.kiko_live_board(p_code text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  v_game public.games := public.kiko_live_tick((public.kiko_live_own_game(p_code)).id);
  v_qid uuid;
begin
  select q.id into v_qid from public.kiko_live_questions(v_game) q where q.n = v_game.live_question;
  return public.kiko_live_common(v_game) || jsonb_build_object(
    'open', v_game.closes_at > now(),
    'who', coalesce((
      select jsonb_agg(jsonb_build_object('name', p.name, 'answered', exists (
        select 1 from public.quiz_answers a where a.player_id = p.id and a.question_id = v_qid)) order by p.joined_at)
      from public.players p where p.game_id = v_game.id
    ), '[]')
  );
end;
$$;

-- The teacher's buttons: start, skip (close the question now / next question now), next, pause,
-- resume, auto_on, auto_off. Returns the board.
create or replace function public.kiko_live_control(p_code text, p_action text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  v_game public.games := public.kiko_live_own_game(p_code);
  v_stage text;
begin
  if v_game.closes_at <= now() then
    raise exception using errcode = 'PT422', message = 'This game has closed.', detail = 'rule_broken';
  end if;
  select * into v_game from public.games g where g.id = v_game.id for update;
  v_stage := public.kiko_live_stage(v_game);
  case p_action
    when 'start' then
      if v_stage = 'lobby' then
        v_game := public.kiko_live_step(v_game, 'next');
      end if;
    when 'skip', 'next' then
      if v_stage = 'question' and p_action = 'skip' then
        v_game := public.kiko_live_step(v_game, 'reveal');
      elsif v_stage = 'answer' then
        v_game := public.kiko_live_step(v_game, 'next');
      end if;
    when 'pause' then
      if v_stage = 'question' and not v_game.live_paused then
        update public.games g set live_paused = true, live_ends_at = null,
          live_left_ms = greatest(0, (extract(epoch from (g.live_ends_at - now())) * 1000)::integer)
        where g.id = v_game.id;
      elsif v_stage = 'answer' then
        update public.games g set live_paused = true where g.id = v_game.id;
      end if;
    when 'resume' then
      if v_stage = 'question' and v_game.live_paused then
        update public.games g set live_paused = false, live_ends_at = now() + make_interval(secs => coalesce(g.live_left_ms, 0) / 1000.0),
          live_left_ms = null
        where g.id = v_game.id;
      elsif v_stage = 'answer' and v_game.live_paused then
        update public.games g set live_paused = false, live_revealed_at = now() where g.id = v_game.id;
      end if;
    when 'auto_on' then
      update public.games g set live_auto = true, live_revealed_at = case when v_stage = 'answer' then now() else g.live_revealed_at end
      where g.id = v_game.id;
    when 'auto_off' then
      update public.games g set live_auto = false where g.id = v_game.id;
    else
      raise exception using errcode = 'PT422', message = 'Unknown action.', detail = 'invalid_body';
  end case;
  return public.kiko_live_board(p_code);
end;
$$;

-- ===========================================================================
-- Players
-- ===========================================================================

-- What a player's phone shows now. Also moves the game on when that is due.
create or replace function public.play_live(p_player_id uuid, p_secret text) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games := public.kiko_live_tick(v_player.game_id);
  v_common jsonb;
  v_me record;
  v_mine public.quiz_answers;
  v_q record;
  v_stage text;
begin
  if not v_game.live then
    raise exception using errcode = 'PT422', message = 'This quiz is played at your own pace.', detail = 'invalid_body';
  end if;
  v_common := public.kiko_live_common(v_game);
  v_stage := v_common ->> 'stage';
  select * into v_me from public.kiko_live_ranking(v_game) r where r.id = v_player.id;
  select * into v_q from public.kiko_live_questions(v_game) q where q.n = v_game.live_question;
  select * into v_mine from public.quiz_answers a where a.player_id = v_player.id and a.question_id = v_q.id;
  return v_common || jsonb_build_object(
    'title', v_game.title,
    'name', v_player.name,
    'me', v_player.id,
    'score', v_me.score,
    'place', v_me.place,
    'choice', v_mine.choice, -- this question (null: not answered)
    'correct', case when v_stage = 'answer' then coalesce(v_mine.correct, false) end,
    'gained', case when v_stage = 'answer' then coalesce(v_mine.points, 0) end,
    'streak', case when v_stage in ('answer', 'end') then public.kiko_live_streak(v_game, v_player.id, least(v_game.live_question, public.kiko_live_question_count(v_game))) end,
    'right', case when v_stage = 'end' then (
      select count(*) from public.quiz_answers a where a.player_id = v_player.id and a.correct) end,
    'lobby', case when v_stage = 'lobby' then coalesce((
      select jsonb_agg(p.name order by p.joined_at) from (
        select p.name, p.joined_at from public.players p where p.game_id = v_game.id order by p.joined_at limit 60) p
    ), '[]') end
  );
end;
$$;

-- Right answers in a row, ending with question p_upto (0 when it wasn't right).
create or replace function public.kiko_live_streak(p_game public.games, p_player uuid, p_upto integer) returns integer
language plpgsql stable security definer set search_path = '' as $$
declare
  v_streak integer := 0;
  r record;
begin
  for r in
    select coalesce(a.correct, false) as right_answer
    from public.kiko_live_questions(p_game) q
    left join public.quiz_answers a on a.question_id = q.id and a.player_id = p_player
    where q.n <= p_upto order by q.n desc
  loop
    exit when not r.right_answer;
    v_streak := v_streak + 1;
  end loop;
  return v_streak;
end;
$$;

-- The own-pace quiz view would show questions that aren't open yet: not for live games.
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
  if v_game.live then
    raise exception using errcode = 'PT422', message = 'This quiz is live: everyone answers together.', detail = 'invalid_body';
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

-- Answer one question (the first answer counts). Own pace: returns whether it was right, the
-- right answer, the "why" line and the score. Live: only the open question, points for speed and
-- streak, and nothing about right or wrong until the question closes (returns {choice, live}).
create or replace function public.play_answer_quiz(p_player_id uuid, p_secret text, p_question_id uuid, p_choice integer)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_q public.quiz_questions;
  v_a public.quiz_answers;
  v_rules jsonb := public.kiko_live_rules();
  v_points integer;
  v_streak integer;
  v_share double precision;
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

  if not v_game.live then
    insert into public.quiz_answers (player_id, question_id, choice, correct, points)
    values (v_player.id, v_q.id, p_choice, p_choice = v_q.answer, case when p_choice = v_q.answer then 100 else 0 end)
    on conflict (player_id, question_id) do nothing;
    select * into v_a from public.quiz_answers a where a.player_id = v_player.id and a.question_id = v_q.id;
    return jsonb_build_object(
      'choice', v_a.choice, 'correct', v_a.correct, 'answer', v_q.answer, 'why', v_q.why,
      'score', (select sum(a.points) from public.quiz_answers a where a.player_id = v_player.id)
    );
  end if;

  v_game := public.kiko_live_tick(v_game.id);
  if public.kiko_live_stage(v_game) <> 'question'
     or v_q.id is distinct from (select q.id from public.kiko_live_questions(v_game) q where q.n = v_game.live_question) then
    raise exception using errcode = 'PT422', message = 'Too late: that question has closed.', detail = 'rule_broken';
  end if;
  if v_game.live_paused then
    raise exception using errcode = 'PT422', message = 'The quiz is paused. Wait a moment and try again.', detail = 'rule_broken';
  end if;
  v_points := 0;
  if p_choice = v_q.answer then
    v_share := least(1, greatest(0, extract(epoch from (v_game.live_ends_at - now())) / v_game.question_seconds));
    v_points := (v_rules ->> 'min_points')::integer
      + round(((v_rules ->> 'max_points')::integer - (v_rules ->> 'min_points')::integer) * v_share)::integer;
    v_streak := public.kiko_live_streak(v_game, v_player.id, v_game.live_question - 1);
    v_points := v_points + least((v_rules ->> 'streak_bonus_max')::integer, (v_rules ->> 'streak_bonus')::integer * v_streak);
  end if;
  insert into public.quiz_answers (player_id, question_id, choice, correct, points)
  values (v_player.id, v_q.id, p_choice, p_choice = v_q.answer, v_points)
  on conflict (player_id, question_id) do nothing;
  select * into v_a from public.quiz_answers a where a.player_id = v_player.id and a.question_id = v_q.id;
  -- The last answer closes the question straight away for everyone.
  perform public.kiko_live_tick(v_game.id);
  return jsonb_build_object('choice', v_a.choice, 'live', true);
end;
$$;

-- What a player may see before joining: now also whether the quiz is live.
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
      'code', v_game.code, 'kind', 'quiz', 'title', v_game.title, 'closes_at', v_game.closes_at, 'live', v_game.live,
      'question_count', (select count(*) from public.quiz_questions q where q.set_id = v_game.quiz_set_id and q.quiz = v_game.quiz)
    );
  end if;
  select * into v_tour from public.tours t where t.id = v_game.tour_id;
  return jsonb_build_object(
    'code', v_game.code, 'kind', 'tour', 'title', v_game.title, 'closes_at', v_game.closes_at,
    'description', v_tour.description, 'level', v_tour.level, 'aim', v_tour.aim,
    'meeting_point', v_tour.meeting_point, 'in_order', v_tour.in_order, 'final_task', v_tour.final_task,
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

-- ===========================================================================
-- Who may call what
-- ===========================================================================

do $$
declare
  f text;
begin
  foreach f in array array[
    'kiko_live_rules()', 'kiko_live_questions(public.games)', 'kiko_live_question_count(public.games)',
    'kiko_live_answered(public.games)', 'kiko_live_due(public.games)', 'kiko_live_step(public.games, text)',
    'kiko_live_tick(uuid)', 'kiko_live_ranking(public.games)', 'kiko_live_stage(public.games)', 'kiko_live_ms_left(public.games)',
    'kiko_live_common(public.games)', 'kiko_live_own_game(text)', 'kiko_live_streak(public.games, uuid, integer)'
  ] loop
    execute format('revoke all on function public.%s from public, anon, authenticated', f);
  end loop;
  execute 'revoke all on function public.kiko_start_game(text, uuid, integer, integer, boolean, integer) from public, anon';
  execute 'grant execute on function public.kiko_start_game(text, uuid, integer, integer, boolean, integer) to authenticated';
  foreach f in array array['kiko_live_board(text)', 'kiko_live_control(text, text)'] loop
    execute format('revoke all on function public.%s from public, anon', f);
    execute format('grant execute on function public.%s to authenticated', f);
  end loop;
  foreach f in array array['play_live(uuid, text)', 'play_quiz(uuid, text)', 'play_answer_quiz(uuid, text, uuid, integer)', 'play_game(text)'] loop
    execute format('revoke all on function public.%s from public', f);
    execute format('grant execute on function public.%s to anon, authenticated', f);
  end loop;
end $$;
