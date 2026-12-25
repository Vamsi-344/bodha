package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"bodha/backend/internal/auth"
	"bodha/backend/internal/catalog"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestIntegration(t *testing.T) {
	url := os.Getenv("BODHA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set BODHA_TEST_DATABASE_URL to disposable bodha_test database")
	}
	ctx := context.Background()
	db, e := pgxpool.New(ctx, url)
	if e != nil {
		t.Fatal(e)
	}
	var name string
	if e = db.QueryRow(ctx, "SELECT current_database()").Scan(&name); e != nil || name != "bodha_test" {
		t.Fatal("integration tests require database named bodha_test")
	}
	if _, e = db.Exec(ctx, "DROP TABLE IF EXISTS schema_migrations"); e != nil {
		t.Fatal(e)
	}
	up, e := os.ReadFile("../../migrations/001_foundation.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	down, e := os.ReadFile("../../migrations/001_foundation.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	catalogUp, e := os.ReadFile("../../migrations/002_catalog.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	catalogDown, e := os.ReadFile("../../migrations/002_catalog.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(catalogDown)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(down)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(up)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(catalogUp)); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		defer db.Close()
		if _, err := db.Exec(ctx, string(catalogDown)); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec(ctx, string(down)); err != nil {
			t.Error(err)
		}
	})
	f, e := os.Open("../../../content/catalog.yaml")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	cat, e := catalog.Load(f)
	if e != nil {
		t.Fatal(e)
	}
	if e = catalog.Sync(ctx, db, cat); e != nil {
		t.Fatal(e)
	}
	changed := cat
	changed.Challenges = append([]catalog.Challenge(nil), cat.Challenges...)
	changed.Challenges[0].Title += " changed"
	if e = catalog.Sync(ctx, db, changed); e == nil {
		t.Fatal("catalog version mutation should fail")
	}
	router := (&Server{DB: db, Catalog: cat, Origin: "http://localhost:3000"}).Router()
	request := func(method, path string, body any, cookies []*http.Cookie, csrf, origin string) *httptest.ResponseRecorder {
		var b bytes.Buffer
		if body != nil {
			json.NewEncoder(&b).Encode(body)
		}
		req := httptest.NewRequest(method, path, &b)
		req.RemoteAddr = "127.0.0.1:1111"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	register := func(email string) ([]*http.Cookie, string) {
		t.Helper()
		invite, e := auth.Token()
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(ctx, "INSERT INTO invitations(token_hash,expires_at) VALUES($1,now()+interval '1 hour')", auth.HashToken(invite)); e != nil {
			t.Fatal(e)
		}
		body := map[string]string{"invite": invite, "email": email, "password": "a long enough password"}
		w := request("POST", "/api/v1/auth/register", body, nil, "", "http://localhost:3000")
		if w.Code != 201 {
			t.Fatalf("register: %d %s", w.Code, w.Body)
		}
		var out struct {
			CSRF string `json:"csrfToken"`
		}
		json.Unmarshal(w.Body.Bytes(), &out)
		again := request("POST", "/api/v1/auth/register", body, nil, "", "http://localhost:3000")
		if again.Code != 400 {
			t.Fatalf("invite reused: %d", again.Code)
		}
		return w.Result().Cookies(), out.CSRF
	}
	owner, csrf := register("owner@example.test")
	other, _ := register("other@example.test")
	body := map[string]any{"domain": "dsa", "goal": "Learn search", "level": "beginner", "minutesPerDay": 30, "language": "en-IN", "diagnosticAnswers": map[string]string{"dsa-1": "sorted", "dsa-2": "empty", "dsa-3": "halve"}}
	if w := request("POST", "/api/v1/paths", body, owner, "wrong", "http://localhost:3000"); w.Code != 403 {
		t.Fatalf("csrf: %d", w.Code)
	}
	if w := request("POST", "/api/v1/paths", body, owner, csrf, "http://evil.example"); w.Code != 403 {
		t.Fatalf("origin: %d", w.Code)
	}
	w := request("POST", "/api/v1/paths", body, owner, csrf, "http://localhost:3000")
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var path struct {
		ID string `json:"id"`
	}
	json.Unmarshal(w.Body.Bytes(), &path)
	if w = request("GET", "/api/v1/paths/"+path.ID, nil, other, "", ""); w.Code != 404 {
		t.Fatalf("cross-owner read: %d", w.Code)
	}
	if w = request("GET", "/api/v1/paths/"+path.ID, nil, owner, "", ""); w.Code != 200 {
		t.Fatalf("owner read: %d %s", w.Code, w.Body)
	}
	body["diagnosticAnswers"] = map[string]string{"dsa-1": "sorted", "dsa-2": "long", "dsa-3": "halve"}
	w = request("POST", "/api/v1/paths", body, owner, csrf, "http://localhost:3000")
	if w.Code != 201 {
		t.Fatalf("create review path: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &path); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/api/v1/paths/"+path.ID, nil, owner, "", "")
	var reviewPath struct {
		Review bool `json:"diagnosticReview"`
		Items  []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reviewPath) != nil || !reviewPath.Review || len(reviewPath.Items) == 0 || reviewPath.Items[0].ID != "dsa-search-foundations" {
		t.Fatalf("diagnostic review path: %d %s", w.Code, w.Body)
	}
	if w = request("POST", "/api/v1/auth/logout", map[string]string{}, owner, csrf, "http://localhost:3000"); w.Code != 204 {
		t.Fatalf("logout: %d", w.Code)
	}
	if w = request("GET", "/api/v1/me", nil, owner, "", ""); w.Code != 401 {
		t.Fatalf("revoked session: %d", w.Code)
	}
	credentials := map[string]string{"email": "owner@example.test", "password": "wrong password"}
	if w = request("POST", "/api/v1/auth/login", credentials, nil, "", "http://localhost:3000"); w.Code != 401 {
		t.Fatalf("invalid credentials: %d", w.Code)
	}
	credentials["password"] = "a long enough password"
	w = request("POST", "/api/v1/auth/login", credentials, nil, "", "http://localhost:3000")
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	newCookies := w.Result().Cookies()
	w = request("POST", "/api/v1/auth/login", credentials, newCookies, "", "http://localhost:3000")
	if w.Code != 200 {
		t.Fatalf("rotate session: %d", w.Code)
	}
	rotated := w.Result().Cookies()
	if w = request("GET", "/api/v1/me", nil, newCookies, "", ""); w.Code != 401 {
		t.Fatalf("old session after rotation: %d", w.Code)
	}
	if _, e = db.Exec(ctx, "UPDATE sessions SET expires_at=now()-interval '1 second' WHERE user_id=(SELECT id FROM users WHERE email=$1)", "owner@example.test"); e != nil {
		t.Fatal(e)
	}
	if w = request("GET", "/api/v1/me", nil, rotated, "", ""); w.Code != 401 {
		t.Fatalf("expired session: %d", w.Code)
	}
}
