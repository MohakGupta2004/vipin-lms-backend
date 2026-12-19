package models

import (
	"context"
	"database/sql"
	"fmt"
)

// liveSiblingBatchesSQL is liveSiblingBatches with a %s where the course is named. courses s is the
// course itself and courses t is another batch of it; the query returns one column, t.id.
const liveSiblingBatchesSQL = `SELECT t.id FROM courses s
	JOIN courses t ON t.batch_group_id = s.batch_group_id AND t.instructor_id = s.instructor_id
	  AND t.id <> s.id AND t.deleted_at IS NULL AND t.status <> 'archived'
	WHERE s.id = %s`

// liveSiblingBatches is the SQL for the other live batches of one course: same batch group, same
// instructor, not deleted and not archived. Draft, published and private batches all count.
// courseParam is a SQL expression for the course's id, such as "$1".
func liveSiblingBatches(courseParam string) string {
	return fmt.Sprintf(liveSiblingBatchesSQL, courseParam)
}

// scanCourseIDs reads the course_id of every row and closes the rows. The queries that use it RETURNING
// course_id once per sibling that got a copy.
func scanCourseIDs(rows *sql.Rows) ([]string, error) {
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

// ListLiveBatches returns the other live batches of a course in batch order, for the course owner.
// It returns an empty list when the course has no live sibling.
func (r *CourseRepository) ListLiveBatches(ctx context.Context, courseID string) ([]Course, error) {
	query := `SELECT ` + courseColumnsC + `
		FROM courses c
		WHERE c.id IN (` + liveSiblingBatches("$1") + `)
		ORDER BY c.batch_number, c.id`
	return r.queryCourses(ctx, query, courseID)
}
