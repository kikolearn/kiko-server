-- Treasure hunt tours (12 Dec 2026): a tour can show one stop at a time (in_order, the default)
-- and have an optional final piece of writing (final_task: {"prompt": text, "wordTarget": 20-300}).
-- Stop tasks may ask for N full sentences ("sentences" inside the stops jsonb, no column).
-- The private app has the same columns. The web player follows them: in order, a stop can only be
-- reached after the stops before it (in the tour's order, up to the aim), and the final task is
-- answered under the stop and task id '_final' once the stops are done. Safe to run twice.

-- Tours saved before this keep working as they did (groups choose); new tours are hunts.
alter table public.tours add column if not exists in_order boolean not null default false;
alter table public.tours alter column in_order set default true;
alter table public.tours add column if not exists final_task jsonb;

alter table public.tours drop constraint if exists tours_final_task_shape;
alter table public.tours add constraint tours_final_task_shape check (
  final_task is null
  or (
    jsonb_typeof(final_task) = 'object'
    and char_length(coalesce(final_task ->> 'prompt', '')) between 1 and 300
    and jsonb_typeof(final_task -> 'wordTarget') = 'number'
    and (final_task ->> 'wordTarget')::numeric between 20 and 300
  )
);

-- How many stops make the whole tour for a player: the aim, or every stop if there are fewer.
create or replace function public.kiko_tour_goal(p_tour public.tours) returns integer
language sql immutable set search_path = '' as $$
  select least(p_tour.aim, jsonb_array_length(p_tour.stops));
$$;
revoke all on function public.kiko_tour_goal(public.tours) from public, anon, authenticated;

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

-- A tour player's progress, now with their final writing.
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
    ), '{}'),
    'final_answer', (
      select ta.answer from public.tour_answers ta
      where ta.player_id = v_player.id and ta.stop_id = '_final' and ta.task_id = '_final'
    )
  );
end;
$$;

-- Reach a stop. In order: only after every stop before it (up to the goal) has been reached.
create or replace function public.play_reach_stop(
  p_player_id uuid, p_secret text, p_stop_id text, p_lat double precision, p_lng double precision, p_code_word text
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_tour public.tours;
  v_stop jsonb;
  v_index integer;
  v_how text;
  v_metres double precision;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  select * into v_tour from public.tours t where t.id = v_game.tour_id;
  select e.s, e.n into v_stop, v_index from jsonb_array_elements(v_tour.stops) with ordinality as e(s, n)
  where e.s ->> 'id' = p_stop_id;
  if v_stop is null then
    raise exception using errcode = 'PT404', message = 'That stop isn''t on this tour.', detail = 'not_found';
  end if;
  if exists (select 1 from public.tour_visits v where v.player_id = v_player.id and v.stop_id = p_stop_id) then
    return v_stop -> 'tasks';
  end if;
  if v_tour.in_order and (
    v_index > public.kiko_tour_goal(v_tour)
    or exists (
      select 1 from jsonb_array_elements(v_tour.stops) with ordinality as e(s, n)
      where e.n < v_index
        and not exists (select 1 from public.tour_visits v where v.player_id = v_player.id and v.stop_id = e.s ->> 'id')
    )
  ) then
    raise exception using errcode = 'PT403', message = 'Finish the stop before this one first.', detail = 'not_allowed';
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

-- Save (or change) a written answer: a task at a reached stop, or the final task ('_final') once
-- the player has reached the tour's goal.
create or replace function public.play_answer_task(p_player_id uuid, p_secret text, p_stop_id text, p_task_id text, p_answer text)
returns void language plpgsql security definer set search_path = '' as $$
declare
  v_player public.players := public.kiko_player(p_player_id, p_secret);
  v_game public.games;
  v_tour public.tours;
begin
  select * into v_game from public.games g where g.id = v_player.game_id;
  select * into v_tour from public.tours t where t.id = v_game.tour_id;
  if p_stop_id = '_final' then
    if v_tour.final_task is null or p_task_id <> '_final' then
      raise exception using errcode = 'PT404', message = 'This tour has no final task.', detail = 'not_found';
    end if;
    if (select count(*) from public.tour_visits v where v.player_id = v_player.id) < public.kiko_tour_goal(v_tour) then
      raise exception using errcode = 'PT403', message = 'Finish the stops first.', detail = 'not_allowed';
    end if;
  else
    if not exists (select 1 from public.tour_visits v where v.player_id = v_player.id and v.stop_id = p_stop_id) then
      raise exception using errcode = 'PT403', message = 'Reach this stop first.', detail = 'not_allowed';
    end if;
    if not exists (
      select 1 from jsonb_array_elements(v_tour.stops) s, jsonb_array_elements(s -> 'tasks') k
      where s ->> 'id' = p_stop_id and k ->> 'id' = p_task_id
    ) then
      raise exception using errcode = 'PT404', message = 'That task isn''t at this stop.', detail = 'not_found';
    end if;
  end if;
  if char_length(trim(coalesce(p_answer, ''))) not between 1 and 2000 then
    raise exception using errcode = 'PT422', message = 'Please write an answer (up to 2,000 characters).', detail = 'invalid_body';
  end if;
  insert into public.tour_answers (player_id, stop_id, task_id, answer) values (v_player.id, p_stop_id, p_task_id, trim(p_answer))
  on conflict (player_id, stop_id, task_id) do update set answer = excluded.answer, updated_at = now();
end;
$$;
