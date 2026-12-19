package models

import "testing"

func TestCloneQuestions(t *testing.T) {
	yes := true
	questions := []Question{{
		QuestionText: "2+2?",
		Options: []QuestionOption{
			{OptionText: "4", IsCorrect: &yes},
			{OptionText: "5", IsCorrect: boolPtr(false)},
		},
	}}

	clones := cloneQuestions(questions)
	clones[0].Options[0].OptionText = "four"
	clones[0].QuestionText = "changed"

	if questions[0].QuestionText != "2+2?" {
		t.Errorf("clone changed original question text to %q", questions[0].QuestionText)
	}
	if questions[0].Options[0].OptionText != "4" {
		t.Errorf("clone changed original option text to %q", questions[0].Options[0].OptionText)
	}
	if len(clones) != 1 || len(clones[0].Options) != 2 {
		t.Fatalf("clone has wrong shape: %+v", clones)
	}
}

func boolPtr(v bool) *bool {
	return &v
}
