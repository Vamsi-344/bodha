package httpapi

import "testing"

func TestAllowsOrigin(t *testing.T) {
	const local = "http://localhost:3000"
	const loopback = "http://127.0.0.1:3000"
	const hosted = "https://bodha.vamsisethu.com"
	for _, tt := range []struct {
		configured, request string
		secure, want        bool
	}{
		{local, local, false, true},
		{local, loopback, false, true},
		{loopback, local, false, true},
		{loopback, "http://localhost:3001", false, false},
		{loopback, "http://localhost.example:3000", false, false},
		{hosted, hosted, true, true},
		{hosted, local, true, false},
		{hosted, "", true, false},
	} {
		s := Server{Origin: tt.configured, Secure: tt.secure}
		if got := s.allowsOrigin(tt.request); got != tt.want {
			t.Errorf("configured %q, request %q: got %v, want %v", tt.configured, tt.request, got, tt.want)
		}
	}
}
