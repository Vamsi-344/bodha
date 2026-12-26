package lab

import (
	"errors"
	"testing"
)

func TestOnlyImplementedExerciseIsAdmitted(t *testing.T) {
	id := "123e4567-e89b-12d3-a456-426614174000"
	input := CreateInput{PathID: id, ChallengeID: "dsa-binary-search", ChallengeVersion: 1}
	if err := validate(id, id, input); err != nil {
		t.Fatalf("implemented exercise rejected: %v", err)
	}
	input.ChallengeID = "dsa-boundary-search"
	if err := validate(id, id, input); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unimplemented exercise accepted: %v", err)
	}
}
