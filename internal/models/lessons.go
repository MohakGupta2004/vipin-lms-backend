package models

import (
	"context"
	"database/sql"
	"time"
)

// Lesson is one chapter of a course. PDF notes hang off a lesson.
type Lesson struct {
	ID          string    `json:"id"`
	CourseID    string    `json:"courseId"`
	Title       string    `json:"title"`
	LessonType  string    `json:"lessonType"`
	Content     string    `json:"content"`
	IsFree      bool      `json:"isFree"`
	IsPublished bool      `json:"isPublished"`
	Position    int       `json:"position"`
	CreatedAt   time.Time `json:"createdAt"`
	Notes       []Note    `json:"notes,omitempty"`
	// Locked is set for users previewing a course they are not enrolled in: the lesson's notes,
	// quizzes and videos stay closed unless they are free on their own.
	Locked bool `json:"locked,omitempty"`

	SyncID string `json:"-"` // links the same chapter in the other batches; see batch_sync.go
	// SyncedCourseIDs lists the other batches a new lesson was also added to (create response only).
	SyncedCourseIDs []string `json:"syncedCourseIds,omitempty"`
}

type LessonRepository struct {
	db *sql.DB
}

func NewLessonRepository(db *sql.DB) *LessonRepository {
	return &LessonRepository{
		db: db,
	}
}

// CourseAccess says how a user relates to a course. It returns sql.ErrNoRows if the course
// does not exist or is deleted.
//   - isInstructor: the user is the course's instructor_id (the caller still checks the role).
//   - enrolledTier: the course is published and the user has an enrollment that is still valid;
//     it is that enrollment's tier. Students never see the content of draft or archived courses.
//   - previewable: the user may look at the course without an enrollment (see coursePreviewableSQL).
func (r *LessonRepository) CourseAccess(ctx context.Context, courseID, userID string) (access CourseAccessInfo, err error) {
	query := `
		SELECT c.instructor_id = $1,
		       ` + coursePreviewableSQL + `,
		       c.is_free,
		       COALESCE((
		           SELECT e.tier FROM enrollments e
		           WHERE e.course_id = c.id
		             AND c.status = 'published'
		             AND e.user_id = $1
		             AND e.status IN ('active', 'completed')
		             AND (e.expires_at IS NULL OR e.expires_at > now())
		           ORDER BY CASE e.tier WHEN 'ultra' THEN 3 WHEN 'premium' THEN 2 ELSE 1 END DESC
		           LIMIT 1
		       ), '')
		FROM courses c
		WHERE c.id = $2 AND c.deleted_at IS NULL`

	err = r.db.QueryRowContext(ctx, query, userID, courseID).
		Scan(&access.IsInstructor, &access.Previewable, &access.Free, &access.EnrolledTier)
	return access, err
}

// CourseAccessInfo is what CourseAccess knows about one user and one course.
type CourseAccessInfo struct {
	IsInstructor bool // the user's id is the course's instructor_id
	EnrolledTier Tier // tier of the user's valid enrollment in the published course; "" = not enrolled
	Previewable  bool // published, public and not hidden by the user's enrollment in another batch
	Free         bool // the whole course is free
}

// CreateLesson saves a new lesson at the end of the course and fills in the generated fields. When
// syncBatches is set, the lesson is also added to the end of every live sibling batch that has no copy yet.
func (r *LessonRepository) CreateLesson(ctx context.Context, l *Lesson, syncBatches bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	query := `INSERT INTO lessons (course_id, title, lesson_type, content, is_free, is_published, position)
		VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6,
		        (SELECT COALESCE(MAX(position), 0) + 1 FROM lessons WHERE course_id = $1 AND deleted_at IS NULL))
		RETURNING id, position, created_at, sync_id`

	err = tx.QueryRowContext(ctx, query, l.CourseID, l.Title, l.LessonType, l.Content, l.IsFree, l.IsPublished).
		Scan(&l.ID, &l.Position, &l.CreatedAt, &l.SyncID)
	if err != nil {
		return err
	}

	if syncBatches {
		// The copy keeps the source's sync_id, so edits and deletes follow it to this batch later.
		rows, err := tx.QueryContext(ctx, `INSERT INTO lessons (course_id, title, lesson_type, content, is_free, is_published, position, sync_id)
			SELECT sib.id, $1, $2, NULLIF($3, ''), $4, $5,
			       (SELECT COALESCE(MAX(position), 0) + 1 FROM lessons x WHERE x.course_id = sib.id AND x.deleted_at IS NULL),
			       $6
			FROM (`+liveSiblingBatches("$7")+`) sib
			RETURNING course_id`,
			l.Title, l.LessonType, l.Content, l.IsFree, l.IsPublished, l.SyncID, l.CourseID)
		if err != nil {
			return err
		}
		if l.SyncedCourseIDs, err = scanCourseIDs(rows); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListLessons returns a course's lessons in order. Unpublished lessons are left out unless includeUnpublished is set.
func (r *LessonRepository) ListLessons(ctx context.Context, courseID string, includeUnpublished bool) ([]Lesson, error) {
	query := `SELECT id, course_id, title, lesson_type, COALESCE(content, ''),
		       is_free, is_published, position, created_at, sync_id
		FROM lessons
		WHERE course_id = $1 AND deleted_at IS NULL AND ($2 OR is_published)
		ORDER BY position, created_at`

	rows, err := r.db.QueryContext(ctx, query, courseID, includeUnpublished)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	lessons := []Lesson{}
	for rows.Next() {
		var l Lesson
		err := rows.Scan(&l.ID, &l.CourseID, &l.Title, &l.LessonType, &l.Content,
			&l.IsFree, &l.IsPublished, &l.Position, &l.CreatedAt, &l.SyncID)
		if err != nil {
			return nil, err
		}
		lessons = append(lessons, l)
	}
	return lessons, rows.Err()
}

// GetLesson returns one lesson that is not deleted, or sql.ErrNoRows.
func (r *LessonRepository) GetLesson(ctx context.Context, lessonID string) (*Lesson, error) {
	query := `SELECT id, course_id, title, lesson_type, COALESCE(content, ''),
		       is_free, is_published, position, created_at, sync_id
		FROM lessons
		WHERE id = $1 AND deleted_at IS NULL`

	var l Lesson
	err := r.db.QueryRowContext(ctx, query, lessonID).Scan(&l.ID, &l.CourseID, &l.Title, &l.LessonType,
		&l.Content, &l.IsFree, &l.IsPublished, &l.Position, &l.CreatedAt, &l.SyncID)
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// UpdateLesson saves the editable fields of a lesson in every live batch that has the same chapter.
// It returns sql.ErrNoRows if the lesson does not exist.
func (r *LessonRepository) UpdateLesson(ctx context.Context, l *Lesson) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	query := `UPDATE lessons SET title = $1, content = NULLIF($2, ''), is_free = $3, is_published = $4
		WHERE id = $5 AND deleted_at IS NULL
		RETURNING id, course_id, title, lesson_type, COALESCE(content, ''),
		          is_free, is_published, position, created_at, sync_id`

	err = tx.QueryRowContext(ctx, query, l.Title, l.Content, l.IsFree, l.IsPublished, l.ID).
		Scan(&l.ID, &l.CourseID, &l.Title, &l.LessonType, &l.Content,
			&l.IsFree, &l.IsPublished, &l.Position, &l.CreatedAt, &l.SyncID)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `UPDATE lessons SET title = $1, content = NULLIF($2, ''), is_free = $3, is_published = $4
		WHERE sync_id = $5 AND id <> $6 AND deleted_at IS NULL
		  AND course_id IN (`+liveSiblingBatches("$7")+`)`,
		l.Title, l.Content, l.IsFree, l.IsPublished, l.SyncID, l.ID, l.CourseID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// LinkedLessonIDs returns the lesson and its copies in the other live batches (same sync_id), so the
// caller can delete all of them.
func (r *LessonRepository) LinkedLessonIDs(ctx context.Context, lessonID string) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM lessons
		WHERE deleted_at IS NULL
		  AND (id = $1 OR (sync_id = (SELECT sync_id FROM lessons WHERE id = $1)
		                   AND course_id IN (`+liveSiblingBatches("(SELECT course_id FROM lessons WHERE id = $1)")+`)))`,
		lessonID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DeleteLesson removes a lesson in one transaction: its notes and videos are deleted, its quizzes and the
// lesson itself are soft-deleted (so students' quiz attempts are kept). The videos' folders are queued for
// removal (see VideoRepository.Delete for resweepAfter). It returns the storage keys of the deleted notes'
// files for the caller to remove, or sql.ErrNoRows if the lesson does not exist.
func (r *LessonRepository) DeleteLesson(ctx context.Context, lessonID string, resweepAfter time.Duration) (objectKeys []string, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	var id string
	err = tx.QueryRowContext(ctx, "UPDATE lessons SET deleted_at = now() WHERE id = $1 AND deleted_at IS NULL RETURNING id", lessonID).Scan(&id)
	if err != nil {
		return nil, err
	}

	rows, err := tx.QueryContext(ctx, "DELETE FROM notes WHERE lesson_id = $1 RETURNING object_key", lessonID)
	if err != nil {
		return nil, err
	}
	objectKeys = []string{}
	for rows.Next() {
		var key sql.NullString
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return nil, err
		}
		if key.Valid {
			objectKeys = append(objectKeys, key.String)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `WITH gone AS (
			DELETE FROM videos WHERE lesson_id = $1 RETURNING status, original_key
		), `+queueDeletedVideoFiles("$2")+`
		SELECT count(*) FROM gone`, lessonID, resweepAfter.Seconds())
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, "UPDATE quizzes SET deleted_at = now() WHERE lesson_id = $1 AND deleted_at IS NULL", lessonID)
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `UPDATE flashcards SET deleted_at = now()
		WHERE deck_id IN (SELECT id FROM flashcard_decks WHERE lesson_id = $1) AND deleted_at IS NULL`, lessonID)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE flashcard_decks SET deleted_at = now() WHERE lesson_id = $1 AND deleted_at IS NULL", lessonID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return objectKeys, nil
}

// HasNoteFiles reports whether any note of the lesson has a stored file.
func (r *LessonRepository) HasNoteFiles(ctx context.Context, lessonID string) (bool, error) {
	var exists bool
	query := "SELECT EXISTS (SELECT 1 FROM notes WHERE lesson_id = $1 AND object_key IS NOT NULL)"
	err := r.db.QueryRowContext(ctx, query, lessonID).Scan(&exists)
	return exists, err
}
