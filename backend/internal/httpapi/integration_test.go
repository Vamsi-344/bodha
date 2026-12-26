package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"bodha/backend/internal/auth"
	"bodha/backend/internal/catalog"
	"bodha/backend/internal/lab"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type cleanupRuntime struct {
	calls          int
	fail           bool
	provisionFail  bool
	provisions     int
	lastGeneration int
	lastExpires    time.Time
	running        bool
	statusFail     bool
	onStatus       func()
}

func (r *cleanupRuntime) Running(_ context.Context, _ string, _ int) (bool, error) {
	if r.statusFail {
		return false, errors.New("runner unavailable")
	}
	if r.onStatus != nil {
		r.onStatus()
	}
	return r.running, nil
}

func (r *cleanupRuntime) Provision(_ context.Context, _ string, generation int, expires time.Time) error {
	r.provisions++
	r.lastGeneration, r.lastExpires = generation, expires
	if r.provisionFail {
		return errors.New("runner unavailable")
	}
	return nil
}

func (r *cleanupRuntime) Destroy(_ context.Context, _ string, _ int) error {
	r.calls++
	if r.fail {
		return errors.New("runner unavailable")
	}
	return nil
}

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
	labUp, e := os.ReadFile("../../migrations/003_labs.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	labDown, e := os.ReadFile("../../migrations/003_labs.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	ticketUp, e := os.ReadFile("../../migrations/004_terminal_tickets.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	ticketDown, e := os.ReadFile("../../migrations/004_terminal_tickets.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	ownerUp, e := os.ReadFile("../../migrations/005_lab_request_ownership.up.sql")
	if e != nil {
		t.Fatal(e)
	}
	ownerDown, e := os.ReadFile("../../migrations/005_lab_request_ownership.down.sql")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(ownerDown)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(ticketDown)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(labDown)); e != nil {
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
	if _, e = db.Exec(ctx, string(labUp)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(ticketUp)); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Exec(ctx, string(ownerUp)); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		defer db.Close()
		if _, err := db.Exec(ctx, string(ownerDown)); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec(ctx, string(ticketDown)); err != nil {
			t.Error(err)
		}
		if _, err := db.Exec(ctx, string(labDown)); err != nil {
			t.Error(err)
		}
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
	other, otherCSRF := register("other@example.test")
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
	labBody := map[string]any{"pathId": path.ID, "challengeId": "dsa-binary-search", "challengeVersion": 1}
	if w = request("POST", "/api/v1/labs", labBody, owner, csrf, "http://localhost:3000"); w.Code != 503 {
		t.Fatalf("unavailable runner: %d %s", w.Code, w.Body)
	}
	if w = request("POST", "/api/v1/labs", labBody, other, csrf, "http://localhost:3000"); w.Code != 403 {
		t.Fatalf("cross-user csrf: %d", w.Code)
	}
	if w = request("POST", "/api/v1/labs", labBody, other, otherCSRF, "http://localhost:3000"); w.Code != 404 {
		t.Fatalf("cross-user path: %d", w.Code)
	}
	var ownerID, otherID string
	if e = db.QueryRow(ctx, "SELECT id::text FROM users WHERE email=$1", "owner@example.test").Scan(&ownerID); e != nil {
		t.Fatal(e)
	}
	if e = db.QueryRow(ctx, "SELECT id::text FROM users WHERE email=$1", "other@example.test").Scan(&otherID); e != nil {
		t.Fatal(e)
	}
	store := lab.Store{DB: db, MaxActive: 1}
	input := lab.CreateInput{PathID: path.ID, ChallengeID: "dsa-binary-search", ChallengeVersion: 1}
	key := "f273eacc-08b1-4a95-ae41-2f8bd52ce2b8"
	if _, _, err := store.Create(ctx, otherID, key, input); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("cross-user create: %v", err)
	}
	session, replay, err := store.Create(ctx, ownerID, key, input)
	if err != nil || replay || session.State != "QUEUED" {
		t.Fatalf("create: %#v %v", session, err)
	}
	if again, replay, err := store.Create(ctx, ownerID, key, input); err != nil || !replay || again.ID != session.ID {
		t.Fatalf("replay: %v %v", replay, err)
	}
	if _, _, err := store.Create(ctx, ownerID, "c3f72bb4-f2d0-4fc9-b42a-9ce578003bb1", input); !errors.Is(err, lab.ErrCapacity) {
		t.Fatalf("capacity limit: %v", err)
	}
	changedInput := input
	changedInput.ChallengeID = "dsa-boundary-search"
	if _, _, err := store.Create(ctx, ownerID, key, changedInput); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("idempotency mismatch: %v", err)
	}
	if _, err := store.Get(ctx, otherID, session.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("cross-user get: %v", err)
	}
	if _, err := db.Exec(ctx, "INSERT INTO lab_requests(user_id,request_key,request_hash,lab_session_id) VALUES($1,$2,$3,$4)", otherID, "f85d3d4e-53c4-43b2-833f-617392731903", make([]byte, 32), session.ID); err == nil {
		t.Fatal("database accepted a lab request for another owner")
	}
	if w = request("GET", "/api/v1/labs/"+session.ID, nil, other, "", ""); w.Code != 404 {
		t.Fatalf("cross-user lab API: %d", w.Code)
	}
	if w = request("GET", "/api/v1/labs/"+session.ID, nil, owner, "", ""); w.Code != 200 {
		t.Fatalf("owner lab API: %d", w.Code)
	}
	type leaseResult struct {
		job lab.Job
		err error
	}
	leases := make(chan leaseResult, 2)
	var workers sync.WaitGroup
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func() { defer workers.Done(); j, e := store.Lease(ctx, time.Minute); leases <- leaseResult{j, e} }()
	}
	workers.Wait()
	close(leases)
	var job lab.Job
	leased, empty := 0, 0
	for result := range leases {
		if result.err == nil {
			leased++
			job = result.job
		} else if errors.Is(result.err, pgx.ErrNoRows) {
			empty++
		} else {
			t.Fatalf("lease: %v", result.err)
		}
	}
	if leased != 1 || empty != 1 {
		t.Fatalf("concurrent leases: acquired %d, empty %d", leased, empty)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_jobs SET lease_until=now()-interval '1 second' WHERE id=$1", job.ID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := store.Lease(ctx, time.Minute)
	if err != nil || reclaimed.ID != job.ID || reclaimed.LeaseToken == job.LeaseToken {
		t.Fatalf("lease recovery: %#v %v", reclaimed, err)
	}
	if err = store.FinishLease(ctx, job); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("stale lease: %v", err)
	}
	if _, err = store.IssueTicket(ctx, ownerID, session.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("ticket for queued lab: %v", err)
	}
	wrongJob := reclaimed
	wrongJob.Action = "STOP"
	if err = store.FinishLease(ctx, wrongJob); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("wrong action accepted: %v", err)
	}
	if err = store.FinishLease(ctx, reclaimed); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if ready, e := store.Get(ctx, ownerID, session.ID); e != nil || ready.State != "READY" {
		t.Fatalf("successful provision did not atomically mark ready: %#v %v", ready, e)
	}
	if err = store.FinishLease(ctx, reclaimed); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("completed lease replay accepted: %v", err)
	}
	if _, err = store.IssueTicket(ctx, otherID, session.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("cross-user ticket: %v", err)
	}
	ticket, err := store.IssueTicket(ctx, ownerID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if used, err := store.ConsumeTicket(ctx, otherID, session.ID, ticket); err != nil || used {
		t.Fatalf("cross-user ticket use: %v %v", used, err)
	}
	uses := make(chan bool, 2)
	var consumers sync.WaitGroup
	for i := 0; i < 2; i++ {
		consumers.Add(1)
		go func() {
			defer consumers.Done()
			used, e := store.ConsumeTicket(ctx, ownerID, session.ID, ticket)
			if e != nil {
				t.Errorf("consume ticket: %v", e)
			}
			uses <- used
		}()
	}
	consumers.Wait()
	close(uses)
	consumed := 0
	for used := range uses {
		if used {
			consumed++
		}
	}
	if consumed != 1 {
		t.Fatalf("ticket consumed %d times", consumed)
	}
	staleTicket, err := store.IssueTicket(ctx, ownerID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.RequestReset(ctx, otherID, session.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("cross-user reset: %v", err)
	}
	if err = store.RequestReset(ctx, ownerID, session.ID); err != nil {
		t.Fatalf("request reset: %v", err)
	}
	if _, err = store.IssueTicket(ctx, ownerID, session.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("ticket issued while resetting: %v", err)
	}
	resetJob, err := store.Lease(ctx, time.Minute)
	if err != nil || resetJob.Action != "RESET" {
		t.Fatalf("lease reset: %#v %v", resetJob, err)
	}
	staleReset := resetJob
	staleReset.LeaseToken = "123e4567-e89b-42d3-a456-426614174000"
	if err = store.FinishReset(ctx, staleReset); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("stale reset completed: %v", err)
	}
	if err = store.FinishLease(ctx, resetJob); !errors.Is(err, lab.ErrInvalid) {
		t.Fatalf("reset bypassed destruction transition: %v", err)
	}
	if err = store.FinishReset(ctx, resetJob); err != nil {
		t.Fatalf("complete reset: %v", err)
	}
	if reset, e := store.Get(ctx, ownerID, session.ID); e != nil || reset.State != "PROVISIONING" || reset.Generation != session.Generation+1 {
		t.Fatalf("reset did not create new generation: %#v %v", reset, e)
	}
	if err = store.FinishReset(ctx, resetJob); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("reset replay accepted: %v", err)
	}
	if used, err := store.ConsumeTicket(ctx, ownerID, session.ID, staleTicket); err != nil || used {
		t.Fatalf("stale generation ticket: %v %v", used, err)
	}
	newJob, err := store.Lease(ctx, time.Minute)
	if err != nil || newJob.Action != "PROVISION" || newJob.Generation != session.Generation+1 {
		t.Fatalf("new generation provision job: %#v %v", newJob, err)
	}
	if err = store.FinishLease(ctx, newJob); err != nil {
		t.Fatalf("finish new generation: %v", err)
	}
	if err = store.RequestReset(ctx, ownerID, session.ID); err != nil {
		t.Fatalf("second reset: %v", err)
	}
	resetRuntime := &cleanupRuntime{fail: true}
	if err = store.CleanupOnce(ctx, resetRuntime); err == nil {
		t.Fatal("failed reset destruction was not reported")
	}
	if reset, e := store.Get(ctx, ownerID, session.ID); e != nil || reset.State != "RESETTING" || reset.Generation != session.Generation+1 {
		t.Fatalf("failed destroy changed generation: %#v %v", reset, e)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_jobs SET lease_until=now()-interval '1 second' WHERE lab_session_id=$1 AND action='RESET' AND state='LEASED'", session.ID); err != nil {
		t.Fatal(err)
	}
	resetRuntime.fail = false
	if err = store.CleanupOnce(ctx, resetRuntime); err != nil || resetRuntime.calls != 2 {
		t.Fatalf("reset cleanup retry: %v calls=%d", err, resetRuntime.calls)
	}
	newJob, err = store.Lease(ctx, time.Minute)
	if err != nil || newJob.Action != "PROVISION" || newJob.Generation != session.Generation+2 {
		t.Fatalf("retried reset provision job: %#v %v", newJob, err)
	}
	if err = store.FinishLease(ctx, newJob); err != nil {
		t.Fatalf("finish retried reset generation: %v", err)
	}
	expiredTicket, err := store.IssueTicket(ctx, ownerID, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE terminal_tickets SET expires_at=now()-interval '1 second' WHERE token_hash=$1", auth.HashToken(expiredTicket)); err != nil {
		t.Fatal(err)
	}
	if used, err := store.ConsumeTicket(ctx, ownerID, session.ID, expiredTicket); err != nil || used {
		t.Fatalf("expired ticket: %v %v", used, err)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_sessions SET state='PROVISIONING',generation=generation+1 WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "INSERT INTO lab_jobs(lab_session_id,generation,action) SELECT id,generation,'PROVISION' FROM lab_sessions WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	lateJob, err := store.Lease(ctx, time.Minute)
	if err != nil {
		t.Fatalf("lease deadline test: %v", err)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", session.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.FinishLease(ctx, lateJob); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("expired provision was marked ready: %v", err)
	}
	runtime := &cleanupRuntime{fail: true}
	if err = store.CleanupOnce(ctx, runtime); err == nil {
		t.Fatal("runner failure was not reported")
	}
	if stopped, e := store.Get(ctx, ownerID, session.ID); e != nil || stopped.State != "STOPPING" {
		t.Fatalf("failed cleanup marked expired: %#v %v", stopped, e)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_jobs SET lease_until=now()-interval '1 second' WHERE lab_session_id=$1 AND action='STOP'", session.ID); err != nil {
		t.Fatal(err)
	}
	runtime.fail = false
	if err = store.CleanupOnce(ctx, runtime); err != nil {
		t.Fatalf("cleanup retry: %v", err)
	}
	if stopped, e := store.Get(ctx, ownerID, session.ID); e != nil || stopped.State != "EXPIRED" || runtime.calls != 2 {
		t.Fatalf("cleanup retry did not finalize expiry: %#v %v calls=%d", stopped, e, runtime.calls)
	}
	if err = store.CleanupOnce(ctx, runtime); err != nil || runtime.calls != 2 {
		t.Fatalf("cleanup was not idempotent: %v calls=%d", err, runtime.calls)
	}
	session2, _, err := store.Create(ctx, ownerID, "b65d2d19-2caf-47bf-9207-690c94297948", input)
	if err != nil {
		t.Fatalf("create reset expiry test: %v", err)
	}
	job2, err := store.Lease(ctx, time.Minute)
	if err != nil {
		t.Fatalf("prepare reset expiry: %v", err)
	}
	if err = store.FinishLease(ctx, job2); err != nil {
		t.Fatalf("finish reset expiry setup: %v", err)
	}
	if err = store.RequestReset(ctx, ownerID, session2.ID); err != nil {
		t.Fatal(err)
	}
	reset2, err := store.Lease(ctx, time.Minute)
	if err != nil || reset2.Action != "RESET" {
		t.Fatalf("lease expiring reset: %#v %v", reset2, err)
	}
	if _, err = db.Exec(ctx, "UPDATE lab_sessions SET expires_at=now()-interval '1 second' WHERE id=$1", session2.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.CleanupOnce(ctx, runtime); err != nil {
		t.Fatalf("expiry during reset: %v", err)
	}
	if err = store.FinishReset(ctx, reset2); !errors.Is(err, lab.ErrConflict) {
		t.Fatalf("reset won over expiry: %v", err)
	}
	if expired, e := store.Get(ctx, ownerID, session2.ID); e != nil || expired.State != "EXPIRED" || expired.Generation != session2.Generation {
		t.Fatalf("expiry resurrected reset generation: %#v %v", expired, e)
	}
	session3, _, err := store.Create(ctx, ownerID, "f17d318c-fb00-4797-a004-2fcdbb73f903", input)
	if err != nil {
		t.Fatalf("create provision recovery test: %v", err)
	}
	provisioner := &cleanupRuntime{provisionFail: true}
	if err = store.ProvisionOnce(ctx, provisioner); err == nil {
		t.Fatal("failed provisioning was accepted")
	}
	if provisioner.lastGeneration != session3.Generation || !provisioner.lastExpires.Equal(session3.ExpiresAt) {
		t.Fatal("worker did not pass the authoritative generation and deadline")
	}
	if _, err = db.Exec(ctx, "UPDATE lab_jobs SET lease_until=now()-interval '1 second' WHERE lab_session_id=$1 AND action='PROVISION'", session3.ID); err != nil {
		t.Fatal(err)
	}
	provisioner.provisionFail = false
	if err = store.ProvisionOnce(ctx, provisioner); err != nil {
		t.Fatalf("recover provision: %v", err)
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "PROVISIONING" || state.Generation != session3.Generation+1 || provisioner.calls != 1 {
		t.Fatalf("recovery did not fence old generation: %#v %v", state, e)
	}
	if err = store.ProvisionOnce(ctx, provisioner); err != nil {
		t.Fatalf("provision replacement: %v", err)
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "READY" || provisioner.lastGeneration != session3.Generation+1 || !provisioner.lastExpires.Equal(session3.ExpiresAt) {
		t.Fatalf("replacement generation not ready: %#v %v", state, e)
	}
	provisioner.statusFail = true
	if err = store.ReconcileReady(ctx, provisioner); err == nil {
		t.Fatal("runner status error was ignored")
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "READY" {
		t.Fatalf("runner error changed lab state: %#v %v", state, e)
	}
	provisioner.statusFail = false
	provisioner.running = true
	if err = store.ReconcileReady(ctx, provisioner); err != nil {
		t.Fatal(err)
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "READY" {
		t.Fatalf("running lab was marked failed: %#v %v", state, e)
	}
	provisioner.running = false
	provisioner.onStatus = func() {
		if _, e := db.Exec(ctx, "UPDATE lab_sessions SET generation=generation+1 WHERE id=$1", session3.ID); e != nil {
			t.Fatal(e)
		}
	}
	if err = store.ReconcileReady(ctx, provisioner); err != nil {
		t.Fatal(err)
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "READY" {
		t.Fatalf("stale status changed replacement generation: %#v %v", state, e)
	}
	provisioner.onStatus = nil
	if err = store.ReconcileReady(ctx, provisioner); err != nil {
		t.Fatal(err)
	}
	if state, e := store.Get(ctx, ownerID, session3.ID); e != nil || state.State != "FAILED" {
		t.Fatalf("missing lab remained ready: %#v %v", state, e)
	}
	if _, err = store.IssueTicket(ctx, ownerID, session3.ID); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("ticket issued for missing lab: %v", err)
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
