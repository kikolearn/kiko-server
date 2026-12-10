-- Example content: every new teacher gets one small grammar quiz set and one short GPS tour, so
-- they can press "Start a game" straight after signing up and see how it works.
-- Switch it off with:  update public.server_settings set example_content = false;
-- Safe to run twice.

alter table public.server_settings add column if not exists example_content boolean not null default true;

-- Adds the examples for one teacher. Called by kiko_become_teacher only (not by clients).
create or replace function public.kiko_add_examples(p_host uuid) returns void
language plpgsql security definer set search_path = '' as $$
declare
  v_set uuid;
begin
  insert into public.quiz_sets (host_id, name, levels, grammar, quiz_count)
  values (p_host, 'Example: past simple (A2)', array['A2'], '{"A2": "past simple: regular and irregular verbs"}', 1)
  returning id into v_set;

  insert into public.quiz_questions (set_id, quiz, position, level, kind, prompt, options, answer, why) values
    (v_set, 1, 1, 'A2', 'choose', 'Last weekend Amira ___ her grandmother.', array['visited', 'visit', 'visits', 'was visit'], 0,
     'We use the past simple (visited) for a finished time like last weekend.'),
    (v_set, 1, 2, 'A2', 'choose', 'We ___ to the beach yesterday.', array['goed', 'went', 'go', 'were go'], 1,
     'Go is irregular: the past is went.'),
    (v_set, 1, 3, 'A2', 'right-wrong', '"Did you saw the film?"', array['Right', 'Wrong'], 1,
     'After did we use the base verb: Did you see the film?'),
    (v_set, 1, 4, 'A2', 'right-wrong', '"Tomás bought a new bike in May."', array['Right', 'Wrong'], 0,
     'Buy is irregular: the past is bought.'),
    (v_set, 1, 5, 'A2', 'find-mistake', 'She didn''t liked the soup at the café.', array['didn''t', 'liked', 'the soup', 'at the café'], 1,
     'After didn''t we use the base verb: she didn''t like.'),
    (v_set, 1, 6, 'A2', 'choose', 'Where ___ you go on holiday?', array['did', 'do you', 'was', 'went'], 0,
     'Questions in the past simple use did + the base verb.');

  insert into public.tours (host_id, title, description, level, meeting_point, aim, stops)
  values (
    p_host,
    'Example tour: Greenwich',
    'An example to try the player. Make your own tour for your town with your AI assistant. Each place also opens with its code word.',
    'A2',
    '{"name": "Cutty Sark", "lat": 51.4826, "lng": -0.0096}',
    2,
    '[
      {"id": "market", "name": "Greenwich Market", "area": "Greenwich", "at": {"lat": 51.4810, "lng": -0.0090},
       "radiusM": 40, "clue": "A covered market with food and craft stalls.", "backupCode": "market",
       "tasks": [{"id": "write", "kind": "write", "prompt": "Write about three things you can buy here.", "wordTarget": 30},
                 {"id": "photo", "kind": "photo", "prompt": "Take a photo of your favourite stall."}]},
      {"id": "park-gate", "name": "Greenwich Park gate", "area": "Greenwich", "at": {"lat": 51.4800, "lng": -0.0040},
       "radiusM": 40, "clue": "The big gate into the old royal park.", "backupCode": "gate",
       "tasks": [{"id": "write", "kind": "write", "prompt": "What can people do in this park? Write two sentences.", "wordTarget": 20}]},
      {"id": "observatory", "name": "Royal Observatory", "area": "Greenwich Park", "at": {"lat": 51.4769, "lng": -0.0005},
       "radiusM": 50, "clue": "On the hill, where the time line is.", "backupCode": "time",
       "tasks": [{"id": "talk", "kind": "talk", "prompt": "Ask a visitor where they come from (read the consent script first)."}]}
    ]'
  );
end;
$$;
revoke all on function public.kiko_add_examples(uuid) from public, anon, authenticated;

-- kiko_become_teacher again, now adding the examples for a new teacher.
create or replace function public.kiko_become_teacher(p_display_name text) returns text
language plpgsql security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_email text;
  v_role text;
  v_settings public.server_settings;
  v_base text;
  v_username text;
  v_n integer := 1;
begin
  if v_uid is null then
    raise exception using errcode = 'PT401', message = 'Please sign in first.', detail = 'not_signed_in';
  end if;
  select role into v_role from public.teachers where user_id = v_uid;
  if found then
    return v_role;
  end if;
  select lower(u.email) into v_email from auth.users u where u.id = v_uid;
  if v_email is null then
    raise exception using errcode = 'PT403', message = 'Teacher accounts need an email address.', detail = 'teachers_only';
  end if;
  perform pg_advisory_xact_lock(hashtextextended('kiko_become_teacher', 0));
  select * into v_settings from public.server_settings where id;
  if not exists (select 1 from public.teachers) then
    v_role := 'admin';
  elsif coalesce(v_settings.open_teacher_signup, false) then
    v_role := coalesce(v_settings.new_teacher_role, 'guest_teacher');
  else
    return 'student';
  end if;
  v_base := left(regexp_replace(split_part(v_email, '@', 1), '[^a-z0-9._-]', '', 'g'), 24);
  if char_length(v_base) < 3 then
    v_base := 'teacher';
  end if;
  v_username := v_base;
  while exists (select 1 from public.teachers where username = v_username) loop
    v_n := v_n + 1;
    v_username := v_base || v_n;
  end loop;
  insert into public.teachers (user_id, username, display_name, email, role)
  values (v_uid, v_username, coalesce(nullif(left(trim(p_display_name), 80), ''), v_username), v_email, v_role);
  if coalesce(v_settings.example_content, true) then
    perform public.kiko_add_examples(v_uid);
  end if;
  return v_role;
end;
$$;
