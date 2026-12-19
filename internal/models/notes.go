package models

import (
	"context"
	"database/sql"
	"time"
)

// Note is a PDF an instructor shared on a lesson. It is a row of the notes table with
// visibility "course" and a file attached. Text-only notes (no file) are not returned here.
type Note struct {
	ID          string `json:"id"`
	CourseID    string `json:"courseId"`
	LessonID    string `json:"lessonId"`
	Title       string `json:"title"`
	Description string `json:"description"`
	FileName    string `json:"fileName"`
	SizeBytes   int64  `json:"sizeBytes"`
	// Tiers lists the tiers that can open the note; ultra is implied. IsFree is read-only: free is in Tiers.
	// A free lesson does not make its notes free.
	Tiers        []string  `json:"tiers"`
	IsFree       bool      `json:"isFree"`
	UploadedBy   string    `json:"uploadedBy"`
	UploaderName string    `json:"uploaderName"`
	CreatedAt    time.Time `json:"createdAt"`
	// Locked is set for users previewing a course: they see the note but cannot open it.
	Locked bool `json:"locked,omitempty"`

	ObjectKey       string `json:"-"` // storage location, never sent to clients
	LessonPublished bool   `json:"-"` // students may only see notes of published lessons

	SyncID string `json:"-"` // links the same note in the other batches; see batch_sync.go
	// SyncedCourseIDs lists the other batches a new note was also added to (create response only).
	SyncedCourseIDs []string `json:"syncedCourseIds,omitempty"`
}

type NoteRepository struct {
	db *sql.DB
}

func NewNoteRepository(db *sql.DB) *NoteRepository {
	return &NoteRepository{
		db: db,
	}
}

// Create saves a note row and fills in the generated fields. When syncBatches is set, a copy is added to
// the matching lesson of every live sibling batch, pointing at the same stored file.
func (r *NoteRepository) Create(ctx context.Context, n *Note, syncBatches bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	query := `INSERT INTO notes (author_id, course_id, lesson_id, title, content, visibility, file_name, object_key, size_bytes, tiers)
		VALUES ($1, $2, $3, $4, $5, 'course', $6, $7, $8, $9::text[])
		RETURNING id, created_at, sync_id`

	err = tx.QueryRowContext(ctx, query, n.UploadedBy, n.CourseID, n.LessonID, n.Title, n.Description,
		n.FileName, n.ObjectKey, n.SizeBytes, tiersParam(n.Tiers)).Scan(&n.ID, &n.CreatedAt, &n.SyncID)
	if err != nil {
		return err
	}

	if syncBatches {
		// A sibling without the matching chapter (same lesson sync_id) is skipped.
		rows, err := tx.QueryContext(ctx, `INSERT INTO notes (author_id, course_id, lesson_id, title, content, visibility, file_name, object_key, size_bytes, tiers, sync_id)
			SELECT $1, l.course_id, l.id, $2, $3, 'course', $4, $5, $6, $7::text[], $8
			FROM (`+liveSiblingBatches("$9")+`) sib
			JOIN lessons l ON l.course_id = sib.id AND l.deleted_at IS NULL
			  AND l.sync_id = (SELECT sync_id FROM lessons WHERE id = $10)
			RETURNING course_id`,
			n.UploadedBy, n.Title, n.Description, n.FileName, n.ObjectKey, n.SizeBytes,
			tiersParam(n.Tiers), n.SyncID, n.CourseID, n.LessonID)
		if err != nil {
			return err
		}
		if n.SyncedCourseIDs, err = scanCourseIDs(rows); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const noteSelect = `SELECT n.id, n.course_id, n.lesson_id, COALESCE(n.title, ''), n.content, n.file_name, n.size_bytes, n.tiers, n.is_free,
		n.author_id, u.first_name || ' ' || u.last_name, n.created_at, n.object_key, l.is_published, n.sync_id
	FROM notes n
	JOIN users u ON u.id = n.author_id
	JOIN lessons l ON l.id = n.lesson_id AND l.deleted_at IS NULL
	WHERE n.object_key IS NOT NULL AND n.visibility = 'course' AND n.deleted_at IS NULL`

func scanNote(row interface{ Scan(...any) error }, n *Note) error {
	return row.Scan(&n.ID, &n.CourseID, &n.LessonID, &n.Title, &n.Description, &n.FileName, &n.SizeBytes, scanTiers(&n.Tiers), &n.IsFree,
		&n.UploadedBy, &n.UploaderName, &n.CreatedAt, &n.ObjectKey, &n.LessonPublished, &n.SyncID)
}

// ListByCourse returns a course's PDF notes, newest first. Empty lessonID means all lessons.
// Notes of unpublished lessons are left out unless includeUnpublished is set.
// A limit of 0 means no limit.
func (r *NoteRepository) ListByCourse(ctx context.Context, courseID, lessonID string, includeUnpublished bool, limit, offset int) ([]Note, error) {
	query := noteSelect + `
		AND n.course_id = $1
		AND ($2::uuid IS NULL OR n.lesson_id = $2)
		AND ($3 OR l.is_published)
		ORDER BY n.created_at DESC, n.id DESC
		LIMIT $4 OFFSET $5`

	var limitArg any
	if limit > 0 {
		limitArg = limit
	}
	rows, err := r.db.QueryContext(ctx, query, courseID, nullIfEmpty(lessonID), includeUnpublished, limitArg, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	notes := []Note{}
	for rows.Next() {
		var n Note
		if err := scanNote(rows, &n); err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	return notes, rows.Err()
}

// Get returns one PDF note, or sql.ErrNoRows.
func (r *NoteRepository) Get(ctx context.Context, noteID string) (*Note, error) {
	var n Note
	if err := scanNote(r.db.QueryRowContext(ctx, noteSelect+" AND n.id = $1", noteID), &n); err != nil {
		return nil, err
	}
	return &n, nil
}

// Update saves a PDF note's title, description and tiers in every live batch that has the same note.
// It returns sql.ErrNoRows if the note does not exist.
func (r *NoteRepository) Update(ctx context.Context, n *Note) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	var courseID string
	query := `UPDATE notes SET title = $1, content = $2, tiers = $3::text[]
		WHERE id = $4 AND object_key IS NOT NULL AND deleted_at IS NULL
		RETURNING course_id, sync_id`
	err = tx.QueryRowContext(ctx, query, n.Title, n.Description, tiersParam(n.Tiers), n.ID).
		Scan(&courseID, &n.SyncID)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `UPDATE notes SET title = $1, content = $2, tiers = $3::text[]
		WHERE sync_id = $4 AND id <> $5 AND object_key IS NOT NULL AND deleted_at IS NULL
		  AND course_id IN (`+liveSiblingBatches("$6")+`)`,
		n.Title, n.Description, tiersParam(n.Tiers), n.SyncID, n.ID, courseID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Delete removes the note in every live batch that has the same note and returns the storage keys it
// pointed at. It returns sql.ErrNoRows if the note does not exist.
func (r *NoteRepository) Delete(ctx context.Context, noteID string) (objectKeys []string, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	var key, syncID, courseID string
	err = tx.QueryRowContext(ctx, `DELETE FROM notes
		WHERE id = $1 AND object_key IS NOT NULL
		RETURNING object_key, sync_id, course_id`, noteID).Scan(&key, &syncID, &courseID)
	if err != nil {
		return nil, err
	}
	objectKeys = []string{key}

	rows, err := tx.QueryContext(ctx, `DELETE FROM notes
		WHERE sync_id = $1 AND id <> $2 AND object_key IS NOT NULL
		  AND course_id IN (`+liveSiblingBatches("$3")+`)
		RETURNING object_key`, syncID, noteID, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var copyKey string
		if err := rows.Scan(&copyKey); err != nil {
			return nil, err
		}
		objectKeys = append(objectKeys, copyKey)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return objectKeys, tx.Commit()
}

// FileInUse reports whether any note still points at this stored file. Batches copied from one course
// share their PDFs, so a file may outlive the note it was uploaded with.
func (r *NoteRepository) FileInUse(ctx context.Context, objectKey string) (bool, error) {
	var inUse bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM notes WHERE object_key = $1)", objectKey).Scan(&inUse)
	return inUse, err
}
