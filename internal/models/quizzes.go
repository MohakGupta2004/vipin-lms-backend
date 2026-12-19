package models

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrQuizHasAttempts means the quiz's questions or type cannot be changed because students already attempted it.
var ErrQuizHasAttempts = errors.New("this quiz already has attempts, so its questions or type cannot be changed; create a new quiz instead")

const (
	// QuizTypeMockTest is timed (optionally) and scored, with a pass mark. Answers and explanations are
	// revealed only once the test is submitted.
	QuizTypeMockTest = "mock_test"
	// QuizTypePractice is untimed and unscored; each answer and its explanation is revealed as soon as it is given.
	QuizTypePractice = "practice"
)

// Quiz is a set of single-choice questions on a lesson.
type Quiz struct {
	ID            string     `json:"id"`
	CourseID      string     `json:"courseId"`
	LessonID      string     `json:"lessonId"`
	CreatedBy     string     `json:"createdBy"`
	Title         string     `json:"title"`
	Description   string     `json:"description"`
	Type          string     `json:"type"`         // mock_test or practice
	TimeLimitSec  *int       `json:"timeLimitSec"` // nil = untimed
	PassPercent   *int       `json:"passPercent"`  // nil for practice sets
	Tiers         []string   `json:"tiers"`        // tiers that can open the quiz; ultra is implied
	IsFree        bool       `json:"isFree"`       // read-only: free is in Tiers
	Status        string     `json:"status"`
	QuestionCount int        `json:"questionCount"`
	CreatedAt     time.Time  `json:"createdAt"`
	Questions     []Question `json:"questions,omitempty"`
	// Locked is set for users previewing a course: they see the quiz but cannot open it.
	Locked bool `json:"locked,omitempty"`
	// SyncedCourseIDs lists the other batches a new quiz was also copied to (create response only).
	SyncedCourseIDs []string `json:"syncedCourseIds,omitempty"`
	// SkippedCourseIDs lists the batches whose questions were left alone on edit because students there
	// already attempted the quiz (edit response only).
	SkippedCourseIDs []string `json:"skippedCourseIds,omitempty"`

	SyncID          string `json:"-"` // links the same quiz in the other batches; see batch_sync.go
	LessonPublished bool   `json:"-"` // students may only see quizzes of published lessons
}

// Question is one question of a quiz. Explanation is only sent to the instructor before submission.
type Question struct {
	ID           string           `json:"id"`
	QuestionText string           `json:"questionText"`
	Explanation  string           `json:"explanation,omitempty"`
	Position     int              `json:"position"`
	Options      []QuestionOption `json:"options"`
}

// QuestionOption is one choice of a question. IsCorrect is nil when the answer must stay hidden.
type QuestionOption struct {
	ID         string `json:"id"`
	OptionText string `json:"optionText"`
	IsCorrect  *bool  `json:"isCorrect,omitempty"`
	Position   int    `json:"position"`
}

// QuizAttempt is one graded submission of a quiz by a student.
type QuizAttempt struct {
	ID          string          `json:"id"`
	QuizID      string          `json:"quizId"`
	UserID      string          `json:"userId"`
	StartedAt   time.Time       `json:"startedAt"`
	SubmittedAt time.Time       `json:"submittedAt"`
	Score       *int            `json:"score"`  // nil for practice sets
	Total       *int            `json:"total"`  // nil for practice sets
	Passed      *bool           `json:"passed"` // nil for practice sets
	Answers     []AttemptAnswer `json:"answers,omitempty"`
}

// MockResult is what a student gets back after submitting a mock test: the marks, and every question
// graded with the correct option and explanation for the review. Skipped questions have a nil selectedOptionId.
type MockResult struct {
	AttemptID   string          `json:"attemptId"`
	QuizID      string          `json:"quizId"`
	Score       int             `json:"score"`
	Total       int             `json:"total"`
	Passed      bool            `json:"passed"`
	PassPercent int             `json:"passPercent"`
	SubmittedAt time.Time       `json:"submittedAt"`
	Answers     []AttemptAnswer `json:"answers"`
}

// AttemptAnswer is the student's answer to one question, with the correct answer revealed.
type AttemptAnswer struct {
	QuestionID       string  `json:"questionId"`
	SelectedOptionID *string `json:"selectedOptionId"` // nil = skipped
	CorrectOptionID  string  `json:"correctOptionId"`
	IsCorrect        bool    `json:"isCorrect"`
	Explanation      string  `json:"explanation"`
}

type QuizRepository struct {
	db *sql.DB
}

func NewQuizRepository(db *sql.DB) *QuizRepository {
	return &QuizRepository{
		db: db,
	}
}

// CreateQuiz saves the quiz with all its questions and options and fills in the generated fields.
// If any insert fails, nothing is saved (transaction rollback). When syncBatches is set, the quiz and its
// questions are also copied to the matching lesson of every live sibling batch.
func (r *QuizRepository) CreateQuiz(ctx context.Context, q *Quiz, syncBatches bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	// Rollback does nothing if Commit already succeeded.
	defer tx.Rollback()

	query := `INSERT INTO quizzes (course_id, lesson_id, created_by, title, description, type, time_limit_sec, pass_percent, tiers, status)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8, $9::text[], $10)
		RETURNING id, created_at, sync_id`
	err = tx.QueryRowContext(ctx, query, q.CourseID, q.LessonID, q.CreatedBy, q.Title, q.Description,
		q.Type, q.TimeLimitSec, q.PassPercent, tiersParam(q.Tiers), q.Status).Scan(&q.ID, &q.CreatedAt, &q.SyncID)
	if err != nil {
		return err
	}

	if err := insertQuestions(ctx, tx, q.ID, q.Questions); err != nil {
		return err
	}
	q.QuestionCount = len(q.Questions)

	if syncBatches {
		// Find the matching chapter (same lesson sync_id) in every live sibling; siblings without it are skipped.
		rows, err := tx.QueryContext(ctx, `SELECT sib.id, l.id
			FROM (`+liveSiblingBatches("$1")+`) sib
			JOIN lessons l ON l.course_id = sib.id AND l.deleted_at IS NULL
			  AND l.sync_id = (SELECT sync_id FROM lessons WHERE id = $2)
			ORDER BY sib.id`, q.CourseID, q.LessonID)
		if err != nil {
			return err
		}
		var siblingCourses, siblingLessons []string
		for rows.Next() {
			var courseID, lessonID string
			if err := rows.Scan(&courseID, &lessonID); err != nil {
				rows.Close()
				return err
			}
			siblingCourses = append(siblingCourses, courseID)
			siblingLessons = append(siblingLessons, lessonID)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for i := range siblingCourses {
			var copyID string
			err := tx.QueryRowContext(ctx, `INSERT INTO quizzes (course_id, lesson_id, created_by, title, description, type, time_limit_sec, pass_percent, tiers, status, sync_id)
				VALUES ($1, $2, $3, $4, NULLIF($5, ''), $6, $7, $8, $9::text[], $10, $11)
				RETURNING id`,
				siblingCourses[i], siblingLessons[i], q.CreatedBy, q.Title, q.Description,
				q.Type, q.TimeLimitSec, q.PassPercent, tiersParam(q.Tiers), q.Status, q.SyncID).Scan(&copyID)
			if err != nil {
				return err
			}
			if err := insertQuestions(ctx, tx, copyID, cloneQuestions(q.Questions)); err != nil {
				return err
			}
			q.SyncedCourseIDs = append(q.SyncedCourseIDs, siblingCourses[i])
		}
	}

	return tx.Commit()
}

// cloneQuestions copies questions with their options so inserting them under another quiz does not
// overwrite the ids of the originals.
func cloneQuestions(questions []Question) []Question {
	clones := make([]Question, len(questions))
	for i, qu := range questions {
		clones[i] = qu
		clones[i].Options = append([]QuestionOption(nil), qu.Options...)
	}
	return clones
}

// insertQuestions saves questions with their options under a quiz and fills in their ids.
func insertQuestions(ctx context.Context, tx *sql.Tx, quizID string, questions []Question) error {
	for i := range questions {
		qu := &questions[i]
		query := `INSERT INTO questions (quiz_id, question_text, explanation, position)
			VALUES ($1, $2, NULLIF($3, ''), $4) RETURNING id`
		err := tx.QueryRowContext(ctx, query, quizID, qu.QuestionText, qu.Explanation, qu.Position).Scan(&qu.ID)
		if err != nil {
			return err
		}
		for j := range qu.Options {
			o := &qu.Options[j]
			query := `INSERT INTO question_options (question_id, option_text, is_correct, position)
				VALUES ($1, $2, $3, $4) RETURNING id`
			err := tx.QueryRowContext(ctx, query, qu.ID, o.OptionText, o.IsCorrect != nil && *o.IsCorrect, o.Position).Scan(&o.ID)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// UpdateQuiz saves a quiz's details in every live batch that has the same quiz. When replaceQuestions is
// set, its questions are swapped for q.Questions, which is refused with ErrQuizHasAttempts once anyone has
// attempted the quiz. Copies of the quiz in other batches that have attempts keep their questions (their
// course ids come back in q.SkippedCourseIDs).
// Changing the quiz's type (typeChanged) is refused the same way on the edited quiz.
// It returns sql.ErrNoRows if the quiz does not exist.
func (r *QuizRepository) UpdateQuiz(ctx context.Context, q *Quiz, replaceQuestions, typeChanged bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// FOR UPDATE blocks new attempts (their foreign key check needs this row) until we commit,
	// so no attempt can be saved against questions that are about to be deleted.
	var syncID, courseID string
	err = tx.QueryRowContext(ctx, "SELECT sync_id, course_id FROM quizzes WHERE id = $1 AND deleted_at IS NULL FOR UPDATE", q.ID).
		Scan(&syncID, &courseID)
	if err != nil {
		return err
	}

	query := `UPDATE quizzes SET title = $1, description = NULLIF($2, ''), time_limit_sec = $3,
			pass_percent = $4, tiers = $5::text[], status = $6, type = $7
		WHERE id = $8`
	_, err = tx.ExecContext(ctx, query, q.Title, q.Description, q.TimeLimitSec, q.PassPercent, tiersParam(q.Tiers), q.Status, q.Type, q.ID)
	if err != nil {
		return err
	}

	// The same quiz in the other live batches follows the same details.
	detailsQuery := `UPDATE quizzes SET title = $1, description = NULLIF($2, ''), time_limit_sec = $3,
			pass_percent = $4, tiers = $5::text[], status = $6, type = $7
		WHERE sync_id = $8 AND id <> $9 AND deleted_at IS NULL
		  AND course_id IN (` + liveSiblingBatches("$10") + `)`
	if typeChanged {
		detailsQuery += ` AND NOT EXISTS (SELECT 1 FROM quiz_attempts a WHERE a.quiz_id = quizzes.id)`
	}
	_, err = tx.ExecContext(ctx, detailsQuery,
		q.Title, q.Description, q.TimeLimitSec, q.PassPercent, tiersParam(q.Tiers), q.Status, q.Type, syncID, q.ID, courseID)
	if err != nil {
		return err
	}

	addSkipped := func(cid string) {
		for _, existing := range q.SkippedCourseIDs {
			if existing == cid {
				return
			}
		}
		q.SkippedCourseIDs = append(q.SkippedCourseIDs, cid)
	}
	if typeChanged {
		rows, err := tx.QueryContext(ctx, `SELECT q.course_id
			FROM quizzes q
			WHERE q.sync_id = $1 AND q.id <> $2 AND q.deleted_at IS NULL
			  AND q.course_id IN (`+liveSiblingBatches("$3")+`)
			  AND EXISTS (SELECT 1 FROM quiz_attempts a WHERE a.quiz_id = q.id)`, syncID, q.ID, courseID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var cid string
			if err := rows.Scan(&cid); err != nil {
				rows.Close()
				return err
			}
			addSkipped(cid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
	}

	if replaceQuestions || typeChanged {
		var hasAttempts bool
		err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM quiz_attempts WHERE quiz_id = $1)", q.ID).Scan(&hasAttempts)
		if err != nil {
			return err
		}
		if hasAttempts {
			return ErrQuizHasAttempts
		}
	}

	if replaceQuestions {
		// Options go with their questions (ON DELETE CASCADE).
		if _, err := tx.ExecContext(ctx, "DELETE FROM questions WHERE quiz_id = $1", q.ID); err != nil {
			return err
		}
		if err := insertQuestions(ctx, tx, q.ID, q.Questions); err != nil {
			return err
		}
		q.QuestionCount = len(q.Questions)

		// Copies with attempts keep their questions; the others get the new ones.
		rows, err := tx.QueryContext(ctx, `SELECT q.id, q.course_id, EXISTS (SELECT 1 FROM quiz_attempts a WHERE a.quiz_id = q.id)
			FROM quizzes q
			WHERE q.sync_id = $1 AND q.id <> $2 AND q.deleted_at IS NULL
			  AND q.course_id IN (`+liveSiblingBatches("$3")+`)`, syncID, q.ID, courseID)
		if err != nil {
			return err
		}
		var copyIDs, copyCourses []string
		var copyHasAttempts []bool
		for rows.Next() {
			var id, cid string
			var hasAttempts bool
			if err := rows.Scan(&id, &cid, &hasAttempts); err != nil {
				rows.Close()
				return err
			}
			copyIDs = append(copyIDs, id)
			copyCourses = append(copyCourses, cid)
			copyHasAttempts = append(copyHasAttempts, hasAttempts)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for i := range copyIDs {
			if copyHasAttempts[i] {
				addSkipped(copyCourses[i])
				continue
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM questions WHERE quiz_id = $1", copyIDs[i]); err != nil {
				return err
			}
			if err := insertQuestions(ctx, tx, copyIDs[i], cloneQuestions(q.Questions)); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

// SoftDelete hides a quiz in every live batch that has the same quiz. Attempts are kept. It returns
// sql.ErrNoRows if the quiz does not exist.
func (r *QuizRepository) SoftDelete(ctx context.Context, quizID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var syncID, courseID string
	err = tx.QueryRowContext(ctx, "SELECT sync_id, course_id FROM quizzes WHERE id = $1 AND deleted_at IS NULL", quizID).
		Scan(&syncID, &courseID)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `UPDATE quizzes SET deleted_at = now()
		WHERE deleted_at IS NULL
		  AND (id = $1 OR (sync_id = $2 AND course_id IN (`+liveSiblingBatches("$3")+`)))`,
		quizID, syncID, courseID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// quizColumns are the columns scanQuiz reads, from quizzes aliased q joined to its lesson aliased l.
const quizColumns = `q.id, q.course_id, q.lesson_id, q.created_by, q.title, COALESCE(q.description, ''),
		q.type, q.time_limit_sec, q.pass_percent, q.tiers, q.is_free, q.status,
		(SELECT COUNT(*) FROM questions qu WHERE qu.quiz_id = q.id), q.created_at, l.is_published, q.sync_id`

const quizSelect = `SELECT ` + quizColumns + `
	FROM quizzes q
	JOIN lessons l ON l.id = q.lesson_id AND l.deleted_at IS NULL
	WHERE q.deleted_at IS NULL`

func scanQuiz(row interface{ Scan(...any) error }, q *Quiz) error {
	var timeLimit, passPercent sql.NullInt32
	err := row.Scan(&q.ID, &q.CourseID, &q.LessonID, &q.CreatedBy, &q.Title, &q.Description,
		&q.Type, &timeLimit, &passPercent, scanTiers(&q.Tiers), &q.IsFree, &q.Status, &q.QuestionCount, &q.CreatedAt, &q.LessonPublished, &q.SyncID)
	if err != nil {
		return err
	}
	if timeLimit.Valid {
		v := int(timeLimit.Int32)
		q.TimeLimitSec = &v
	}
	if passPercent.Valid {
		v := int(passPercent.Int32)
		q.PassPercent = &v
	}
	return nil
}

// GetQuiz returns one quiz without its questions, or sql.ErrNoRows.
func (r *QuizRepository) GetQuiz(ctx context.Context, quizID string) (*Quiz, error) {
	var q Quiz
	if err := scanQuiz(r.db.QueryRowContext(ctx, quizSelect+" AND q.id = $1", quizID), &q); err != nil {
		return nil, err
	}
	return &q, nil
}

// UpdateStatus changes a quiz's status in every live batch that has the same quiz. It returns
// sql.ErrNoRows if the quiz does not exist.
func (r *QuizRepository) UpdateStatus(ctx context.Context, quizID, status string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var syncID, courseID string
	err = tx.QueryRowContext(ctx, "SELECT sync_id, course_id FROM quizzes WHERE id = $1 AND deleted_at IS NULL", quizID).
		Scan(&syncID, &courseID)
	if err != nil {
		return err
	}

	_, err = tx.ExecContext(ctx, `UPDATE quizzes SET status = $1
		WHERE deleted_at IS NULL
		  AND (id = $2 OR (sync_id = $3 AND course_id IN (`+liveSiblingBatches("$4")+`)))`,
		status, quizID, syncID, courseID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ListByLesson returns a lesson's quizzes, oldest first. Drafts are left out unless includeDrafts is set.
// A non-empty quizType keeps only quizzes of that type.
func (r *QuizRepository) ListByLesson(ctx context.Context, lessonID string, includeDrafts bool, quizType string) ([]Quiz, error) {
	query := quizSelect + `
		AND q.lesson_id = $1 AND ($2 OR q.status = 'published') AND ($3 = '' OR q.type = $3)
		ORDER BY q.created_at, q.id`

	rows, err := r.db.QueryContext(ctx, query, lessonID, includeDrafts, quizType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	quizzes := []Quiz{}
	for rows.Next() {
		var q Quiz
		if err := scanQuiz(rows, &q); err != nil {
			return nil, err
		}
		quizzes = append(quizzes, q)
	}
	return quizzes, rows.Err()
}

// ListQuestions returns a quiz's questions in order, each with its options in order.
// Correct answers and explanations are always filled in; the caller hides them if needed.
func (r *QuizRepository) ListQuestions(ctx context.Context, quizID string) ([]Question, error) {
	query := `SELECT qu.id, qu.question_text, COALESCE(qu.explanation, ''), qu.position,
		       o.id, o.option_text, o.is_correct, o.position
		FROM questions qu
		JOIN question_options o ON o.question_id = qu.id
		WHERE qu.quiz_id = $1
		ORDER BY qu.position, qu.id, o.position, o.id`

	rows, err := r.db.QueryContext(ctx, query, quizID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	questions := []Question{}
	for rows.Next() {
		var qu Question
		var o QuestionOption
		var isCorrect bool
		err := rows.Scan(&qu.ID, &qu.QuestionText, &qu.Explanation, &qu.Position,
			&o.ID, &o.OptionText, &isCorrect, &o.Position)
		if err != nil {
			return nil, err
		}
		o.IsCorrect = &isCorrect
		if n := len(questions); n == 0 || questions[n-1].ID != qu.ID {
			questions = append(questions, qu)
		}
		last := &questions[len(questions)-1]
		last.Options = append(last.Options, o)
	}
	return questions, rows.Err()
}

// CreateAttempt saves a graded attempt with all its answers and fills in the generated fields.
func (r *QuizRepository) CreateAttempt(ctx context.Context, a *QuizAttempt) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	query := `INSERT INTO quiz_attempts (user_id, quiz_id, submitted_at, score, total, passed)
		VALUES ($1, $2, now(), $3, $4, $5)
		RETURNING id, started_at, submitted_at`
	err = tx.QueryRowContext(ctx, query, a.UserID, a.QuizID, a.Score, a.Total, a.Passed).
		Scan(&a.ID, &a.StartedAt, &a.SubmittedAt)
	if err != nil {
		return err
	}

	for _, ans := range a.Answers {
		_, err := tx.ExecContext(ctx, `INSERT INTO attempt_answers (attempt_id, question_id, selected_option_id, is_correct)
			VALUES ($1, $2, $3, $4)`, a.ID, ans.QuestionID, ans.SelectedOptionID, ans.IsCorrect)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

// ListAttempts returns a user's submitted attempts at a quiz, newest first, each with its graded
// answers in question order, the correct option and the explanation.
func (r *QuizRepository) ListAttempts(ctx context.Context, quizID, userID string) ([]QuizAttempt, error) {
	query := `SELECT id, quiz_id, user_id, started_at, submitted_at, score, total, passed
		FROM quiz_attempts
		WHERE quiz_id = $1 AND user_id = $2 AND submitted_at IS NOT NULL
		ORDER BY submitted_at DESC, id DESC`

	rows, err := r.db.QueryContext(ctx, query, quizID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	attempts := []QuizAttempt{}
	for rows.Next() {
		var a QuizAttempt
		var score, total sql.NullInt32
		var passed sql.NullBool
		err := rows.Scan(&a.ID, &a.QuizID, &a.UserID, &a.StartedAt, &a.SubmittedAt, &score, &total, &passed)
		if err != nil {
			return nil, err
		}
		if score.Valid {
			v := int(score.Int32)
			a.Score = &v
		}
		if total.Valid {
			v := int(total.Int32)
			a.Total = &v
		}
		if passed.Valid {
			a.Passed = &passed.Bool
		}
		attempts = append(attempts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(attempts) == 0 {
		return attempts, nil
	}

	answers, err := r.listAttemptAnswers(ctx, quizID, userID)
	if err != nil {
		return nil, err
	}
	for i := range attempts {
		attempts[i].Answers = answers[attempts[i].ID]
	}
	return attempts, nil
}

// listAttemptAnswers returns the answers of all a user's attempts at a quiz, keyed by attempt id.
func (r *QuizRepository) listAttemptAnswers(ctx context.Context, quizID, userID string) (map[string][]AttemptAnswer, error) {
	query := `SELECT aa.attempt_id, aa.question_id, aa.selected_option_id,
		       COALESCE(correct.id::text, ''), aa.is_correct, COALESCE(qu.explanation, '')
		FROM attempt_answers aa
		JOIN quiz_attempts qa ON qa.id = aa.attempt_id
		JOIN questions qu ON qu.id = aa.question_id
		LEFT JOIN LATERAL (
		    SELECT o.id FROM question_options o
		    WHERE o.question_id = qu.id AND o.is_correct
		    ORDER BY o.position LIMIT 1
		) correct ON true
		WHERE qa.quiz_id = $1 AND qa.user_id = $2 AND qa.submitted_at IS NOT NULL
		ORDER BY aa.attempt_id, qu.position, qu.id`

	rows, err := r.db.QueryContext(ctx, query, quizID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	answers := map[string][]AttemptAnswer{}
	for rows.Next() {
		var attemptID string
		var selected sql.NullString
		var a AttemptAnswer
		err := rows.Scan(&attemptID, &a.QuestionID, &selected, &a.CorrectOptionID, &a.IsCorrect, &a.Explanation)
		if err != nil {
			return nil, err
		}
		if selected.Valid {
			a.SelectedOptionID = &selected.String
		}
		answers[attemptID] = append(answers[attemptID], a)
	}
	return answers, rows.Err()
}
