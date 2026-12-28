package httpapi

import "testing"

func TestConfigMapCheck(t *testing.T) {
	valid := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: app-config\ndata:\n  APP_MESSAGE: hello\n"
	if message := configMapCheck(valid); message != "" {
		t.Fatal(message)
	}
	for _, input := range []string{valid + "---\nkind: Secret\n", "kind: ConfigMap\n", "kind: ["} {
		if configMapCheck(input) == "" {
			t.Fatalf("accepted invalid manifest %q", input)
		}
	}
}
