-- Content can be kept in sync across the live batches of one course. Rows that are "the same item" in
-- different batches share one sync_id; an item that only lives in one batch has a sync_id nobody else has.
ALTER TABLE lessons ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE notes ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE quizzes ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE videos ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE flashcard_decks ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE flashcards ADD COLUMN sync_id UUID NOT NULL DEFAULT gen_random_uuid();

-- The create choice ("also add to the other batches") has to survive between RequestUpload and ConfirmUpload.
ALTER TABLE videos ADD COLUMN sync_batches BOOLEAN NOT NULL DEFAULT false;

CREATE INDEX lessons_sync_id_idx ON lessons (sync_id);
CREATE INDEX notes_sync_id_idx ON notes (sync_id);
CREATE INDEX quizzes_sync_id_idx ON quizzes (sync_id);
CREATE INDEX videos_sync_id_idx ON videos (sync_id);
CREATE INDEX flashcard_decks_sync_id_idx ON flashcard_decks (sync_id);
CREATE INDEX flashcards_sync_id_idx ON flashcards (sync_id);

-- Link the copies that already exist, by matching inside each batch group. A group is only linked when no
-- course has two rows in it and it spans 2 or more courses. Children use the parent's new sync_id, so the
-- steps must stay in this order.

-- 1. lessons (chapters): same title.
UPDATE lessons l
SET sync_id = g.sync_id
FROM courses c,
     (
         SELECT c.batch_group_id, l.title,
                (array_agg(l.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM lessons l
         JOIN courses c ON c.id = l.course_id
         WHERE l.deleted_at IS NULL AND c.deleted_at IS NULL
         GROUP BY c.batch_group_id, l.title
         HAVING COUNT(*) = COUNT(DISTINCT l.course_id) AND COUNT(DISTINCT l.course_id) >= 2
     ) g
WHERE c.id = l.course_id
  AND c.batch_group_id = g.batch_group_id
  AND l.title = g.title
  AND l.deleted_at IS NULL;

-- 2. PDF notes the instructor shared: same lesson and same stored file.
UPDATE notes n
SET sync_id = g.sync_id
FROM courses c, lessons l,
     (
         SELECT c.batch_group_id, l.sync_id AS lesson_sync_id, n.object_key,
                (array_agg(n.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM notes n
         JOIN courses c ON c.id = n.course_id
         JOIN lessons l ON l.id = n.lesson_id
         WHERE n.visibility = 'course' AND n.object_key IS NOT NULL AND n.deleted_at IS NULL
           AND l.deleted_at IS NULL AND c.deleted_at IS NULL
         GROUP BY c.batch_group_id, l.sync_id, n.object_key
         HAVING COUNT(*) = COUNT(DISTINCT n.course_id) AND COUNT(DISTINCT n.course_id) >= 2
     ) g
WHERE c.id = n.course_id
  AND l.id = n.lesson_id
  AND c.batch_group_id = g.batch_group_id
  AND l.sync_id = g.lesson_sync_id
  AND n.object_key = g.object_key
  AND n.visibility = 'course' AND n.object_key IS NOT NULL AND n.deleted_at IS NULL;

-- 3. quizzes (tests, mock tests included): same lesson, title and type.
UPDATE quizzes q
SET sync_id = g.sync_id
FROM courses c, lessons l,
     (
         SELECT c.batch_group_id, l.sync_id AS lesson_sync_id, q.title, q.type,
                (array_agg(q.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM quizzes q
         JOIN courses c ON c.id = q.course_id
         JOIN lessons l ON l.id = q.lesson_id
         WHERE q.deleted_at IS NULL AND l.deleted_at IS NULL AND c.deleted_at IS NULL
         GROUP BY c.batch_group_id, l.sync_id, q.title, q.type
         HAVING COUNT(*) = COUNT(DISTINCT q.course_id) AND COUNT(DISTINCT q.course_id) >= 2
     ) g
WHERE c.id = q.course_id
  AND l.id = q.lesson_id
  AND c.batch_group_id = g.batch_group_id
  AND l.sync_id = g.lesson_sync_id
  AND q.title = g.title
  AND q.type = g.type
  AND q.deleted_at IS NULL;

-- 4. offline videos only: Meet recordings belong to the batch that attended them.
UPDATE videos v
SET sync_id = g.sync_id
FROM courses c, lessons l,
     (
         SELECT c.batch_group_id, l.sync_id AS lesson_sync_id, v.original_key,
                (array_agg(v.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM videos v
         JOIN courses c ON c.id = v.course_id
         JOIN lessons l ON l.id = v.lesson_id
         WHERE v.kind = 'offline' AND l.deleted_at IS NULL AND c.deleted_at IS NULL
         GROUP BY c.batch_group_id, l.sync_id, v.original_key
         HAVING COUNT(*) = COUNT(DISTINCT v.course_id) AND COUNT(DISTINCT v.course_id) >= 2
     ) g
WHERE c.id = v.course_id
  AND l.id = v.lesson_id
  AND c.batch_group_id = g.batch_group_id
  AND l.sync_id = g.lesson_sync_id
  AND v.original_key = g.original_key
  AND v.kind = 'offline';

-- 5. flashcard decks: one per lesson, or the course-wide deck (lesson_id NULL).
UPDATE flashcard_decks d
SET sync_id = g.sync_id
FROM courses c,
     (
         SELECT c.batch_group_id, l.sync_id AS lesson_sync_id,
                (array_agg(d.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM flashcard_decks d
         JOIN courses c ON c.id = d.course_id
         LEFT JOIN lessons l ON l.id = d.lesson_id AND l.deleted_at IS NULL
         WHERE d.deleted_at IS NULL AND c.deleted_at IS NULL
           AND (d.lesson_id IS NULL OR l.id IS NOT NULL)
         GROUP BY c.batch_group_id, l.sync_id
         HAVING COUNT(*) = COUNT(DISTINCT d.course_id) AND COUNT(DISTINCT d.course_id) >= 2
     ) g
WHERE c.id = d.course_id
  AND c.batch_group_id = g.batch_group_id
  AND (SELECT l.sync_id FROM lessons l WHERE l.id = d.lesson_id AND l.deleted_at IS NULL)
      IS NOT DISTINCT FROM g.lesson_sync_id
  AND d.deleted_at IS NULL
  AND (d.lesson_id IS NULL OR EXISTS (SELECT 1 FROM lessons l WHERE l.id = d.lesson_id AND l.deleted_at IS NULL));

-- 6. flashcards: same deck and same front text.
UPDATE flashcards f
SET sync_id = g.sync_id
FROM flashcard_decks d,
     (
         SELECT d.sync_id AS deck_sync_id, f.front,
                (array_agg(f.sync_id ORDER BY c.batch_number))[1] AS sync_id
         FROM flashcards f
         JOIN flashcard_decks d ON d.id = f.deck_id AND d.deleted_at IS NULL
         JOIN courses c ON c.id = d.course_id
         WHERE f.deleted_at IS NULL AND c.deleted_at IS NULL
         GROUP BY d.sync_id, f.front
         HAVING COUNT(*) = COUNT(DISTINCT d.course_id) AND COUNT(DISTINCT d.course_id) >= 2
     ) g
WHERE d.id = f.deck_id
  AND d.sync_id = g.deck_sync_id
  AND f.front = g.front
  AND f.deleted_at IS NULL;
