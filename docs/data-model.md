# The data model and its rules

All data lives in Postgres (Supabase). The server never uses a service key: it passes on the
teacher's own sign-in token, so **row-level security (RLS) decides** what each call may see or
change. Players have no account; they only reach a few `play_*` functions.

The tables are made by the files in `../supabase/migrations/` (run in order, each safe to run twice).

## Who's who

| Table | What it holds | Who may read / change it |
| --- | --- | --- |
| `teachers` | One row per teacher account: username, display name, role (`admin`, `teacher`, `guest_teacher`, `student` = switched off) | A teacher sees their own row; admins see everyone. Nobody changes their own role. |
| `organizations` | Labels for groups of people (not used for rules yet) | Anyone signed in reads |
| `server_settings` | One row: open sign-up, the role for new teachers, example content | Nobody through the API: only the database's own functions read it; the database owner changes it |

`kiko_become_teacher` (called after sign-up) makes the teacher row: the first person ever becomes
`admin`, later ones get `server_settings.new_teacher_role` (default `guest_teacher`), or nothing
if sign-up is closed.

## A teacher's things

Every one of these is **own rows only, teachers only**: a row belongs to the teacher in its
`host_id` / `created_by` column, and a switched-off teacher sees nothing.

| Table | What it holds |
| --- | --- |
| `classes`, `class_students` | A class (name, target level) and its students' names |
| `class_sets`, `class_set_pages` | Marked writing: one set per class task, one page per student (text, levels, corrections) |
| `quiz_sets`, `quiz_questions` | Grammar quizzes: a set has several quizzes; each question has options, the answer and "why" |
| `tours` | GPS tours: the meeting point and the stops (a JSON list with places, clues, tasks and code words), `in_order` (treasure hunt: one stop at a time) and an optional `final_task` |
| `question_sets`, `set_questions` | Speaking questions with follow-ups. Private by default; a set shared "by link" can be read with its share code, and an admin can make a set "public" (listed for everyone) |
| `reading_texts` | A teacher's own texts for reading activities: title, level, optional weekly theme, 2-8 parts, questions, word hints and finds (scanning questions). Only the owner reads or changes one |
| `mcp_usage` | One row per change or AI call, for the daily limits. A teacher can add rows, never change or delete them |
| `response_cache` | Kept AI marking results (so the same essay isn't paid for twice). Nobody reads the table itself: only two database functions do, by the essay's fingerprint |

## Games (the web player)

| Table | What it holds | Rules |
| --- | --- | --- |
| `games` | A started quiz or tour: random 6-letter code, which quiz or tour, closing time, locked; for a live quiz: `live`, `question_seconds` and where it is (`live_question`, `live_ends_at`, `live_revealed_at`, `live_paused`, `live_auto`) | The teacher who started it. They may only close or lock it; it must play their own quiz or tour; open at most 14 days (a showcase game never closes) |
| `players` | A name and the SHA-256 of the player's secret (the secret itself is only in their cookie) | The game's teacher reads and may remove them |
| `quiz_answers`, `tour_visits`, `tour_answers` | What each player answered or reached | The game's teacher reads |

Players reach games only through `play_game`, `play_join`, `play_quiz`, `play_answer_quiz`,
`play_ranking`, `play_tour`, `play_reach_stop` and `play_answer_task` (security definer
functions). They check the player's secret on every call, never show an answer before it is
given or a code word before a stop is reached, and limit joins (300 a game, 60 a minute).
A live quiz uses `play_live` (what the phone shows; it also moves the game on when that is due)
and refuses `play_quiz`, which would show questions that aren't open yet. The teacher's screen
uses `kiko_live_board` and `kiko_live_control` (only for their own live games).

## Showcase

| Table | What it holds | Rules |
| --- | --- | --- |
| `showcase` | Hand-picked items: link name (slug), kind, title, its never-closing game or public question set | Nobody reads it directly. Admins add and remove through `kiko_showcase_add` / `kiko_showcase_remove` (they copy the item into `server_settings.showcase_owner`'s account); anyone reads `showcase_list` / `showcase_item` |

A showcase game has no 300-player limit; its players are deleted after 30 days.

## Tested

`contract-tests/rls_test.go` checks these rules straight against PostgREST: another teacher, a
switched-off teacher, a signed-in non-teacher and someone with no sign-in can't read, change or
delete a teacher's things. `game_safety_test.go` does the same for games.
