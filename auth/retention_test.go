package auth_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/database"
)

func TestRefreshRetentionSQLite(t *testing.T) {
	db, err := database.Open(config.DatabaseConfig{
		Driver: config.DatabaseDriverSQLite,
		DSN:    "file:" + filepath.Join(t.TempDir(), "retention.db") + "?cache=shared&_fk=1",
	})
	if err != nil {
		t.Fatalf("database.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := auth.Migrate(db.DB); err != nil {
		t.Fatal(err)
	}
	runRefreshRetention(t, db)
}

// refreshRows returns the ids of the user's refresh_tokens rows, oldest first.
func refreshRows(t *testing.T, db *database.DB, userID uint) []uint {
	t.Helper()
	ids := []uint{}
	if err := db.Model(&auth.RefreshToken{}).Where("user_id = ?", userID).Order("id").Pluck("id", &ids).Error; err != nil {
		t.Fatal(err)
	}
	return ids
}

// seedExpired writes n rows of the user whose tokens expired at expiry.
func seedExpired(t *testing.T, db *database.DB, userID uint, n int, expiry time.Time) {
	t.Helper()
	rows := make([]auth.RefreshToken, n)
	for i := range rows {
		rows[i] = auth.RefreshToken{UserID: userID, TokenHash: fmt.Sprintf("seed-%d-%d-%d", userID, expiry.UnixNano(), i), ExpiresAt: expiry}
	}
	if err := db.CreateInBatches(rows, 200).Error; err != nil {
		t.Fatal(err)
	}
}

// runRefreshRetention runs the scenarios of the refresh_tokens retention
// (#578) against db; SQLite, PostgreSQL and MySQL all run them.
func runRefreshRetention(t *testing.T, db *database.DB) {
	t.Helper()
	const day = 24 * time.Hour
	var n int
	newEnv := func(t *testing.T, refresh time.Duration) (sessionsEnv, *stepClock) {
		t.Helper()
		n++
		e := newSessionsEnv(t, db, fmt.Sprintf("retention-%d-%d", time.Now().UnixNano(), n), time.Minute, refresh)
		clock := &stepClock{now: time.Now()}
		auth.SetClock(e.svc, clock)
		return e, clock
	}
	row := func(t *testing.T, e sessionsEnv, pair auth.TokenPair) uint {
		t.Helper()
		id, err := auth.AuthenticatedRow(e.ctx, e.svc, pair.AccessToken)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	expectRows := func(t *testing.T, userID uint, want ...uint) {
		t.Helper()
		if got := refreshRows(t, db, userID); !slices.Equal(got, want) {
			t.Fatalf("refresh token rows = %v, want %v", got, want)
		}
	}

	t.Run("a sign-in deletes the user's rows a week after they expired", func(t *testing.T) {
		e, clock := newEnv(t, time.Hour)
		start := clock.now
		ada, pairs := e.user(t, "ada", 2)
		grace, _ := e.user(t, "grace", 1)
		e.rotate(t, pairs[0])
		old, others := refreshRows(t, db, ada.ID), refreshRows(t, db, grace.ID)

		clock.now = start.Add(time.Hour + 7*day - time.Minute)
		before, err := e.svc.IssueTokens(e.ctx, ada)
		if err != nil {
			t.Fatal(err)
		}
		first := row(t, e, before)
		expectRows(t, ada.ID, append(old, first)...)

		clock.now = start.Add(time.Hour + 7*day + time.Minute)
		after, err := e.svc.IssueTokens(e.ctx, ada)
		if err != nil {
			t.Fatal(err)
		}
		expectRows(t, ada.ID, first, row(t, e, after))
		expectRows(t, grace.ID, others...)
	})

	// The rows of a session that keeps refreshing go too, but not one whose
	// token has yet to expire: presenting that again is still reuse, and ends
	// the session.
	t.Run("a refresh deletes old rows and keeps the reuse rule", func(t *testing.T) {
		e, clock := newEnv(t, 10*day)
		start := clock.now
		ada, pairs := e.user(t, "ada", 1)
		first := row(t, e, pairs[0])
		clock.now = start.Add(9 * day)
		second := e.rotate(t, pairs[0])
		secondRow := row(t, e, second)
		expectRows(t, ada.ID, first, secondRow)
		clock.now = start.Add(17*day + time.Hour)
		third := e.rotate(t, second)
		expectRows(t, ada.ID, secondRow, row(t, e, third))

		if _, err := e.svc.RotateRefresh(e.ctx, pairs[0].RefreshToken); !errors.Is(err, auth.ErrInvalidRefreshToken) {
			t.Fatalf("RotateRefresh(deleted token) = %v, want ErrInvalidRefreshToken", err)
		}
		if !e.authenticates(third) {
			t.Fatal("the deleted token ended the session")
		}
		clock.now = clock.now.Add(time.Hour)
		if _, err := e.svc.RotateRefresh(e.ctx, second.RefreshToken); !errors.Is(err, auth.ErrRefreshReuse) {
			t.Fatalf("RotateRefresh(rotated token) = %v, want ErrRefreshReuse", err)
		}
		if _, err := e.svc.RotateRefresh(e.ctx, third.RefreshToken); err == nil {
			t.Fatal("the session still refreshes after the reuse")
		}
	})

	t.Run("a logout with a rotated token still finds the session", func(t *testing.T) {
		e, clock := newEnv(t, 10*day)
		start := clock.now
		_, pairs := e.user(t, "ada", 1)
		clock.now = start.Add(9 * day)
		second := e.rotate(t, pairs[0])
		clock.now = start.Add(18 * day)
		third := e.rotate(t, second)
		if err := e.svc.RevokeRefresh(e.ctx, second.RefreshToken); err != nil {
			t.Fatalf("RevokeRefresh(rotated token) = %v", err)
		}
		if _, err := e.svc.RotateRefresh(e.ctx, third.RefreshToken); err == nil {
			t.Fatal("the session still refreshes after the logout")
		}
	})

	// With a refresh TTL lowered since, a row expires before the one it
	// replaced. The chain must stay whole for as long as a row before it does.
	t.Run("a kept row keeps its successors", func(t *testing.T) {
		long, clock := newEnv(t, 10*day)
		short, _ := newEnv(t, time.Hour)
		auth.SetClock(short.svc, clock)
		start := clock.now
		ada, pairs := long.user(t, "ada", 1)
		clock.now = start.Add(day)
		second := short.rotate(t, pairs[0])
		clock.now = clock.now.Add(30 * time.Minute)
		short.rotate(t, second)
		chain := refreshRows(t, db, ada.ID)
		if len(chain) != 3 {
			t.Fatalf("rows = %v, want the chain of 3", chain)
		}
		clock.now = start.Add(9 * day)
		if _, err := short.svc.PruneRefreshTokens(short.ctx); err != nil {
			t.Fatal(err)
		}
		expectRows(t, ada.ID, chain...)
		if err := short.svc.RevokeRefresh(short.ctx, pairs[0].RefreshToken); err != nil {
			t.Fatalf("RevokeRefresh(first token) = %v", err)
		}
		clock.now = start.Add(18 * day)
		if _, err := short.svc.PruneRefreshTokens(short.ctx); err != nil {
			t.Fatal(err)
		}
		expectRows(t, ada.ID)
	})

	t.Run("a sign-in deletes a bounded number", func(t *testing.T) {
		e, clock := newEnv(t, time.Hour)
		ada, _ := e.user(t, "ada", 0)
		seedExpired(t, db, ada.ID, 150, clock.now.Add(-8*day))
		for _, want := range []int{51, 2, 3} {
			if _, err := e.svc.IssueTokens(e.ctx, ada); err != nil {
				t.Fatal(err)
			}
			if got := len(refreshRows(t, db, ada.ID)); got != want {
				t.Fatalf("%d refresh token rows after the sign-in, want %d", got, want)
			}
		}
	})

	// SQLite compares times as text with the offset they were written with.
	t.Run("a clock whose offset changed deletes nothing early", func(t *testing.T) {
		e, clock := newEnv(t, time.Hour)
		start := clock.now
		clock.now = start.In(time.FixedZone("", -12*60*60))
		ada, _ := e.user(t, "ada", 1)
		old := refreshRows(t, db, ada.ID)
		clock.now = start.Add(7*day + 30*time.Minute).In(time.FixedZone("", 14*60*60))
		pair, err := e.svc.IssueTokens(e.ctx, ada)
		if err != nil {
			t.Fatal(err)
		}
		expectRows(t, ada.ID, append(old, row(t, e, pair))...)
	})

	t.Run("PruneRefreshTokens covers every user", func(t *testing.T) {
		e, clock := newEnv(t, time.Hour)
		// Leave only this test's rows to delete.
		if _, err := e.svc.PruneRefreshTokens(e.ctx); err != nil {
			t.Fatal(err)
		}
		absent, _ := e.user(t, "absent", 0)
		deleted, _ := e.user(t, "deleted", 0)
		active, pairs := e.user(t, "active", 1)
		seedExpired(t, db, absent.ID, 1100, clock.now.Add(-8*day)) // more than two batches
		seedExpired(t, db, absent.ID, 2, clock.now.Add(-6*day))
		seedExpired(t, db, deleted.ID, 3, clock.now.Add(-8*day))
		seedExpired(t, db, active.ID, 4, clock.now.Add(-8*day))
		if err := db.Delete(&auth.User{}, deleted.ID).Error; err != nil {
			t.Fatal(err)
		}

		canceled, cancel := context.WithCancel(e.ctx)
		cancel()
		if n, err := e.svc.PruneRefreshTokens(canceled); n != 0 || !errors.Is(err, context.Canceled) {
			t.Fatalf("PruneRefreshTokens(canceled) = %d, %v; want 0, context.Canceled", n, err)
		}
		if n, err := e.svc.PruneRefreshTokens(e.ctx); n != 1107 || err != nil {
			t.Fatalf("PruneRefreshTokens() = %d, %v; want 1107, nil", n, err)
		}
		for userID, want := range map[uint]int{absent.ID: 2, deleted.ID: 0, active.ID: 1} {
			if got := len(refreshRows(t, db, userID)); got != want {
				t.Errorf("user %d has %d refresh token rows, want %d", userID, got, want)
			}
		}
		if !e.authenticates(pairs[0]) {
			t.Error("the active session ended")
		}
		if n, err := e.svc.PruneRefreshTokens(e.ctx); n != 0 || err != nil {
			t.Fatalf("PruneRefreshTokens() again = %d, %v; want 0, nil", n, err)
		}
	})

	// On MySQL a delete can lock every row it scans, not only those it deletes
	// (PostgreSQL never does): one user's rows go while another user's session
	// is locked by a refresh. SQLite has one writer at a time.
	t.Run("locks no other user's rows", func(t *testing.T) {
		if db.Name() == "sqlite" {
			t.Skip("SQLite has no row locks")
		}
		e, clock := newEnv(t, time.Hour)
		if _, err := e.svc.PruneRefreshTokens(e.ctx); err != nil {
			t.Fatal(err)
		}
		busy, _ := e.user(t, "busy", 1)
		idle, _ := e.user(t, "idle", 0)
		seedExpired(t, db, idle.ID, 700, clock.now.Add(-8*day)) // most of the table
		if db.Name() == "mysql" {
			// The plan follows the statistics.
			if err := db.Exec("ANALYZE TABLE refresh_tokens").Error; err != nil {
				t.Fatal(err)
			}
		}
		refresh := db.Begin()
		defer refresh.Rollback()
		if err := refresh.Exec("UPDATE refresh_tokens SET revoked_at = NULL, location = 'x' WHERE id = ?", refreshRows(t, db, busy.ID)[0]).Error; err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
		defer cancel()
		if n, err := e.svc.PruneRefreshTokens(ctx); n != 700 || err != nil {
			t.Fatalf("PruneRefreshTokens() = %d, %v; want 700, nil: it waited for another user's row", n, err)
		}
	})

	// The jobs of several processes and the users' own sign-ins and refreshes
	// delete the same rows: each row once, without an error on either side.
	t.Run("concurrent", func(t *testing.T) {
		e, clock := newEnv(t, time.Hour)
		const users = 4
		people := make([]auth.User, users)
		sessions := make([][]auth.TokenPair, users)
		for i := range people {
			people[i], sessions[i] = e.user(t, fmt.Sprintf("u%d", i), 3)
			seedExpired(t, db, people[i].ID, 700, clock.now.Add(-8*day))
		}
		gone, _ := e.user(t, "gone", 0)
		seedExpired(t, db, gone.ID, 700, clock.now.Add(-8*day))
		if err := db.Delete(&auth.User{}, gone.ID).Error; err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				if _, err := e.svc.PruneRefreshTokens(e.ctx); err != nil {
					t.Errorf("PruneRefreshTokens() = %v", err)
				}
			})
		}
		for i := range people {
			for _, pair := range sessions[i] {
				wg.Go(func() {
					for range 3 {
						next, err := e.svc.RotateRefresh(e.ctx, pair.RefreshToken)
						if err != nil {
							t.Errorf("RotateRefresh() = %v", err)
							return
						}
						pair = next
					}
				})
			}
			wg.Go(func() {
				if _, err := e.svc.IssueTokens(e.ctx, people[i]); err != nil {
					t.Errorf("IssueTokens() = %v", err)
				}
			})
		}
		wg.Wait()
		for _, user := range people {
			if got := len(refreshRows(t, db, user.ID)); got != 3*4+1 {
				t.Errorf("user %d has %d refresh token rows, want 13", user.ID, got)
			}
		}
		if got := len(refreshRows(t, db, gone.ID)); got != 0 {
			t.Errorf("the deleted user has %d refresh token rows, want none", got)
		}
	})
}
