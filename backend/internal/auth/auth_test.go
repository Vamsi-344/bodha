package auth

import "testing"

func TestPasswordAndTokens(t *testing.T) {
	h, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(h, "correct horse battery staple") || VerifyPassword(h, "wrong") || VerifyPassword("malformed", "wrong") {
		t.Fatal("password verification failed")
	}
	a, err := Token()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Token()
	if err != nil {
		t.Fatal(err)
	}
	if a == b || len(HashToken(a)) != 32 {
		t.Fatal("invalid tokens")
	}
}
