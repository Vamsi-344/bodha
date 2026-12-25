package catalog

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	const valid = `{"apiVersion":"bodha.io/v1alpha1","challenges":[{"id":"one","version":1,"domain":"dsa","title":"One","lesson":"Learn","prerequisites":[]},{"id":"two","version":1,"domain":"dsa","title":"Two","lesson":"Learn","prerequisites":["one"]}]}`
	cases := []struct {
		name, input string
		wantErr     bool
	}{
		{"valid", valid, false},
		{"unknown field", strings.Replace(valid, `"title":"One"`, `"extra":true,"title":"One"`, 1), true},
		{"duplicate", strings.Replace(valid, `"id":"two"`, `"id":"one"`, 1), true},
		{"missing prerequisite", strings.Replace(valid, `["one"]`, `["missing"]`, 1), true},
		{"cycle", strings.Replace(valid, `"prerequisites":[]`, `"prerequisites":["two"]`, 1), true},
		{"cross domain", strings.Replace(valid, `"id":"two","version":1,"domain":"dsa"`, `"id":"two","version":1,"domain":"go"`, 1), true},
		{"trailing json", valid + `{}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(strings.NewReader(tc.input))
			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestStrictYAML(t *testing.T) {
	valid := "apiVersion: bodha.io/v1alpha1\nchallenges:\n  - id: one\n    version: 1\n    domain: dsa\n    title: One\n    lesson: Learn\n    prerequisites: []\n"
	if _, err := Load(strings.NewReader(valid)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		strings.Replace(valid, "    title: One", "    unknown: true\n    title: One", 1),
		strings.Replace(valid, "    title: One", "    title: One\n    title: Two", 1),
	} {
		if _, err := Load(strings.NewReader(input)); err == nil {
			t.Fatal("expected strict YAML decoding to reject invalid fields")
		}
	}
}
