-- Tests belong to the course, not to a chapter. quizzes.lesson_id stays as it was but is no longer read;
-- new tests leave it NULL. Keeping it lets this run before the new code ships: the old code still finds every test.

-- 1. Quizzes whose lesson was hard deleted were hidden; keep them hidden.
UPDATE quizzes SET deleted_at = now() WHERE lesson_id IS NULL AND deleted_at IS NULL;

-- 2. The same for quizzes of soft deleted lessons.
UPDATE quizzes q SET deleted_at = now()
FROM lessons l
WHERE l.id = q.lesson_id AND l.deleted_at IS NOT NULL AND q.deleted_at IS NULL;

-- 3. Students could not see quizzes of unpublished lessons, so they become drafts.
UPDATE quizzes q SET status = 'draft'
FROM lessons l
WHERE l.id = q.lesson_id AND l.is_published = false;
