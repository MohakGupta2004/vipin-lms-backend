package models

import (
	"strings"
	"testing"
)

func TestLiveSiblingBatches(t *testing.T) {
	got := liveSiblingBatches("$1")
	for _, want := range []string{
		"JOIN courses t ON t.batch_group_id = s.batch_group_id",
		"t.instructor_id = s.instructor_id",
		"t.id <> s.id",
		"t.deleted_at IS NULL",
		"t.status <> 'archived'",
		"WHERE s.id = $1",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("liveSiblingBatches() missing %q:\n%s", want, got)
		}
	}
}
