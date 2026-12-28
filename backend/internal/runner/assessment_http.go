package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

type AssessmentInput struct {
	SessionID  string `json:"sessionId"`
	Generation int    `json:"generation"`
	Revision   string `json:"revision"`
}

func assessmentHandler(runtime LabRuntime) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		evaluator, ok := runtime.(interface {
			ValidateSearch(context.Context, string, int, string) ([]Check, error)
		})
		if !ok {
			http.Error(w, "assessment unavailable", http.StatusServiceUnavailable)
			return
		}
		var in AssessmentInput
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		var extra any
		if decoder.Decode(&in) != nil || decoder.Decode(&extra) != io.EOF || !revisionPattern.MatchString(in.Revision) {
			http.Error(w, "invalid assessment request", http.StatusBadRequest)
			return
		}
		if _, err := name(in.SessionID, in.Generation); err != nil {
			http.Error(w, "invalid assessment identity", http.StatusBadRequest)
			return
		}
		checks, err := evaluator.ValidateSearch(r.Context(), in.SessionID, in.Generation, in.Revision)
		if errors.Is(err, ErrFileConflict) {
			http.Error(w, "revision changed", http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, "assessment unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(checks)
	}
}
