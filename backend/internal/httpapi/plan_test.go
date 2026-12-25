package httpapi

import (
	"bodha/backend/internal/catalog"
	"testing"
)

func TestPlanAddsDiagnosticReviewOnlyWhenNeeded(t *testing.T) {
	challenges := []catalog.Challenge{{ID: "review", Domain: "dsa", DiagnosticReview: true}, {ID: "core", Domain: "dsa"}, {ID: "other", Domain: "go"}}
	in := pathInput{Domain: "dsa", Answers: map[string]string{"dsa-1": "sorted", "dsa-2": "empty", "dsa-3": "halve"}}
	got := plan(challenges, in)
	if len(got) != 1 || got[0].ID != "core" {
		t.Fatalf("correct diagnostic: %#v", got)
	}
	in.Answers["dsa-2"] = "long"
	got = plan(challenges, in)
	if len(got) != 2 || got[0].ID != "review" || got[1].ID != "core" {
		t.Fatalf("review diagnostic: %#v", got)
	}
}
