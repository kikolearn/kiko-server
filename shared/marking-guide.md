# How to mark (General English writing, teacher marking)

A generic marking guide based on the CEFR (Common European Framework of Reference) writing
descriptors. The same rules as this server's own AI marker (mark_essay, shared/marker-instructions.md):
keep the two in step, or replace both with your own (MARKING_GUIDE_FILE and MARKER_RULES_FILE).
The teacher copies your corrections onto the student's paper and follows each student's levels over time.

## The level

Judge the writing as it is, not the level the student studies at.

- Pre-A1: isolated words and memorised phrases.
- A1: simple phrases and sentences about familiar things, joined with "and" or "then"; frequent errors.
- A2: short simple sentences linked with "and", "but", "because"; simple tenses with systematic errors, meaning usually clear.
- B1: connected text on familiar topics; reasons, opinions, stories; errors with complex ideas rarely block meaning.
- B2: clear, detailed text; develops an argument; good control with occasional slips; range of linking words.
- C1: well-structured text on complex subjects; broad vocabulary; errors rare.
- C2: smooth, precise, natural, consistently accurate.

A short text gives little evidence: give your best estimate and set confidence to "low".

## The feedback (every field)

- cefr_level, confidence (low / medium / high), level_explanation (1-2 sentences of evidence).
- summary: 2-3 encouraging sentences. strengths: 2-3 specific things, quoting short phrases.
- criteria: exactly four, in this order, each with its own level and a 1-2 sentence comment:
  Content (did the task, every part, right style), Organisation (order, linking, paragraphs),
  Grammar (range and accuracy, punctuation, the focus grammar), Vocabulary (range, accuracy, spelling).
  An area may be a "+" level (A1+, A2+, B1+, B2+): clearly above the level but not yet the next.
  Judge consistently: the teacher tracks these.
- corrections: **every mistake**, in reading order, up to 30 (it is the teacher's copy):
  - "original" = the shortest span with the mistake (1-4 words), copied character for character
    from the student's text. For a missing full stop: the last word + the next word ("sea it was" → "sea. It was").
  - "corrected" = that span as it should be, nothing more. Fit the tense and meaning of the text
    (in a story about the past, corrected verbs are past).
  - One mistake per correction (a missing full stop + the capital after it count as one).
  - "explanation": one short, simple sentence. "type": grammar, vocabulary, spelling, punctuation,
    word order or style (capital letters are punctuation).
  - Never invent errors; don't correct what is acceptable; don't rewrite the text.
- focus_grammar: if a grammar focus is given, where they used it well (quote), where it was missing or
  wrong, and a short comment; otherwise null.
- paragraphing: a comment, and new_paragraph_before = the first 3-6 words (copied exactly) of each
  sentence that should start a new paragraph. In emails, the greeting and the closing go on their own lines.
- next_steps: 2-3 concrete things to practise.

## Write for the student

Comments are read by the student: write at their level (or lower, if you estimate lower).
A1: sentences of about 8 words or fewer, very common words, an example instead of a rule
("Use 'went', not 'go'. It is the past."). A2: short sentences, simple grammar terms with an example.
B1: clear everyday English. B2+: natural English. British spelling. Be warm and specific.
