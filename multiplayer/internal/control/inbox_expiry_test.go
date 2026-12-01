package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInboxRejectsLeaseExpiredWhileWaitingForLock(t *testing.T) {
	s := newSocialFixture(t)
	h := s.Handler()
	const user, device = "inbox-owner", "inbox-device"
	const sender, senderDevice = "inbox-sender", "sender-device"
	const childID, resource, action = "inbox-child", "inbox-worker", "ask.v1"
	socialRequest(t, h, user, device, http.MethodPut, "/v1/profile", map[string]string{"handle": user}, http.StatusOK)
	socialRequest(t, h, sender, senderDevice, http.MethodPut, "/v1/profile", map[string]string{"handle": sender}, http.StatusOK)
	socialRequest(t, h, sender, senderDevice, http.MethodPost, "/v1/friends/"+user, nil, http.StatusOK)
	socialRequest(t, h, user, device, http.MethodPut, "/v1/friends/"+sender, nil, http.StatusOK)
	socialRequest(t, h, user, device, http.MethodPut, "/v1/resources/"+resource, map[string]any{
		"kind": "agent", "name": "Inbox worker", "actions": []string{action},
	}, http.StatusOK)
	until := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	socialRequest(t, h, user, device, http.MethodPut, "/v1/grants/"+resource+"/"+sender, map[string]any{
		"actions": []string{action}, "expires_at": until, "max_uses": 1,
	}, http.StatusOK)
	socialRequest(t, h, sender, senderDevice, http.MethodPost, "/v1/submissions", map[string]any{
		"id": "inbox-parent", "children": []Addressed{{
			ID: childID, Device: device, Resource: resource, Action: action,
			Envelope: json.RawMessage(`"a..i.c.t"`), ExpiresAt: until,
		}},
	}, http.StatusOK)

	lease := shareResponse[Lease](t, socialRequest(t, h, user, device, http.MethodPost, "/v1/session", nil, http.StatusOK))
	path := fmt.Sprintf("/v1/inbox?generation=%d&session=%s", lease.Generation, lease.Session)
	validPoll := socialRequest(t, h, user, device, http.MethodGet, path, nil, http.StatusOK)
	children := shareResponse[struct{ Children []Child }](t, validPoll).Children
	if len(children) != 1 || children[0].ID != childID || children[0].Status != "pending" {
		t.Fatalf("valid inbox poll returned %+v, want pending child %q", children, childID)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var expiresAt time.Time
	if err := s.pool.QueryRow(ctx, `UPDATE mp_leases SET expires_at=clock_timestamp()+interval '2 seconds'
		WHERE device=$1 AND ready RETURNING expires_at`, device).Scan(&expiresAt); err != nil {
		t.Fatal(err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	var locker int32
	if err := tx.QueryRow(ctx, `SELECT pg_backend_pid() FROM mp_leases WHERE device=$1 FOR UPDATE`, device).Scan(&locker); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	request.Header.Set("Test-User", user)
	request.Header.Set("Test-Device", device)
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(response, request)
	}()
	defer func() {
		cancel()
		<-done
	}()

	// Observe the inbox blocked by this transaction while the lease is valid.
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked, valid bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND $1=ANY(pg_blocking_pids(pid))
		), clock_timestamp()<$2`, locker, expiresAt).Scan(&blocked, &valid); err != nil {
			t.Fatal(err)
		}
		if !valid {
			t.Fatal("lease expired before the inbox lock wait was observed")
		}
		if blocked {
			break
		}
		select {
		case <-done:
			t.Fatalf("inbox poll finished before the lock was released (%d)", response.Code)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
	// Release the row without updating it after expiry on the database clock.
	if _, err := tx.Exec(ctx, `SELECT pg_sleep_until($1)`, expiresAt); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if response.Code != http.StatusConflict {
		t.Fatalf("inbox poll got %d after the lease expired while waiting for its lock, want %d: %s", response.Code, http.StatusConflict, response.Body)
	}
	problem := shareResponse[struct {
		Error    string
		Children json.RawMessage
	}](t, response)
	if problem.Error != "lease is no longer current" || len(problem.Children) != 0 {
		t.Fatalf("expired inbox poll returned error %q and children %s", problem.Error, problem.Children)
	}
}
