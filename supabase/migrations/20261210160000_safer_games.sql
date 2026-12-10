-- Safer games (10 Dec 2026 review, issues #3 and #6). Safe to run twice.
--
-- 1. Game codes from a secure random source (gen_random_uuid uses the operating system's
--    strong random numbers; random() does not and can be guessed).
-- 2. A teacher can lock a game (no new players) and remove a player.
-- 3. play_join: at most GAME_JOINS_PER_MINUTE new players a minute per game, so someone who
--    knows the code can't flood the game with names straight through the database.
-- 4. Teachers' own rights on games are narrower: they may only change closes_at and locked
--    (not which quiz or tour a game plays), a game is open at most 14 days, and a new game must
--    play the teacher's own quiz set or tour.

-- 1 -------------------------------------------------------------------------------------------
create or replace function public.kiko_new_game_code() returns text
language plpgsql volatile set search_path = '' as $$
declare
  v_letters constant text := 'ABCDEFGHJKMNPQRSTUVWXYZ23456789'; -- 31: no 0/O, 1/I/L
  v_code text := '';
  v_bytes bytea;
  v_byte integer;
begin
  while char_length(v_code) < 6 loop
    v_bytes := uuid_send(gen_random_uuid());
    for i in 0..15 loop
      continue when i in (6, 8); -- the uuid's version and variant bits are not random
      v_byte := get_byte(v_bytes, i);
      continue when v_byte >= 248; -- 248 = 8 × 31: keeps every letter equally likely
      v_code := v_code || substr(v_letters, 1 + v_byte % 31, 1);
      exit when char_length(v_code) = 6;
    end loop;
  end loop;
  return v_code;
end;
$$;

-- 2 -------------------------------------------------------------------------------------------
alter table public.games add column if not exists locked boolean not null default false;

grant delete on public.players to authenticated;
drop policy if exists "Teachers remove their games' players" on public.players;
create policy "Teachers remove their games' players" on public.players for delete to authenticated
  using (exists (select 1 from public.games g where g.id = players.game_id and g.host_id = (select auth.uid()))
    and (select public.is_teacher()));

-- 3 -------------------------------------------------------------------------------------------
create index if not exists players_joined_idx on public.players (game_id, joined_at);

create or replace function public.play_join(p_code text, p_name text, p_secret text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare
  GAME_PLAYERS_MAX constant integer := 300;
  GAME_JOINS_PER_MINUTE constant integer := 60;
  v_game public.games := public.kiko_open_game(p_code);
  v_name text := regexp_replace(trim(coalesce(p_name, '')), '\s+', ' ', 'g');
  v_id uuid;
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
  -- One join at a time per game, so the two counts below hold.
  perform pg_advisory_xact_lock(hashtextextended('play_join:' || v_game.id::text, 0));
  if (select count(*) from public.players p where p.game_id = v_game.id) >= GAME_PLAYERS_MAX then
    raise exception using errcode = 'PT422', message = 'This game is full.', detail = 'too_many_items';
  end if;
  if (select count(*) from public.players p where p.game_id = v_game.id and p.joined_at > now() - interval '1 minute') >= GAME_JOINS_PER_MINUTE then
    raise exception using errcode = 'PT422', message = 'Lots of people are joining right now. Please wait a minute and try again.', detail = 'rate_limited';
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
revoke all on function public.play_join(text, text, text) from public;
grant execute on function public.play_join(text, text, text) to anon, authenticated;

-- 4 -------------------------------------------------------------------------------------------
revoke insert, update on public.games from authenticated;
grant insert (kind, quiz_set_id, quiz, tour_id, title, closes_at) on public.games to authenticated;
grant update (closes_at, locked) on public.games to authenticated;

do $$
begin
  if not exists (select 1 from pg_constraint where conname = 'games_open_at_most_14_days') then
    alter table public.games add constraint games_open_at_most_14_days
      check (closes_at <= created_at + interval '14 days') not valid;
  end if;
end $$;

drop policy if exists "Teachers manage their own games" on public.games;
create policy "Teachers manage their own games" on public.games to authenticated
  using (host_id = (select auth.uid()) and (select public.is_teacher()))
  with check (
    host_id = (select auth.uid()) and (select public.is_teacher())
    and (quiz_set_id is null or exists (select 1 from public.quiz_sets s where s.id = games.quiz_set_id and s.host_id = (select auth.uid())))
    and (tour_id is null or exists (select 1 from public.tours t where t.id = games.tour_id and t.host_id = (select auth.uid())))
  );
