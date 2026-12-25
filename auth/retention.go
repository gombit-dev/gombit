package auth

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
)

// refreshTokenRetention is how long a refresh_tokens row stays after its token
// expired. Until then the row is needed: a rotated token presented again is
// reuse, and a logout with it follows replaced_by to the session's head. An
// expired token is refused either way, so what the margin keeps is only the
// distinction between a rotated token and an unknown one, whose refresh clears
// the cookies (errRotationRaced), and room for clocks that disagree. Whether
// the row is revoked does not matter: a revoked one is needed as long, and
// expires within the refresh TTL.
const refreshTokenRetention = 7 * 24 * time.Hour

const (
	// pruneWithSession bounds the rows a sign-in or a refresh deletes. Each
	// writes one, so the rest works off what an older version left behind.
	pruneWithSession = 100
	// pruneBatch bounds one transaction of PruneRefreshTokens, which holds the
	// user's lock.
	pruneBatch = 500
	// pruneUsers is how many users PruneRefreshTokens looks up at a time.
	pruneUsers = 500
)

// PruneRefreshTokens deletes the refresh_tokens rows, of every user, whose
// token expired more than 7 days ago, and returns how many it deleted. No
// session that is still active is touched.
//
// Signing in and refreshing do this for the user in question, so the table does
// not grow without it. It is for the users who do not come back: run it
// periodically (once a day, say) for their rows, with the device details they
// hold, to go too. It works user by user in short transactions, and one that is
// interrupted keeps what it has deleted.
//
// On PostgreSQL and MySQL it can run beside the application and in several
// processes. On SQLite run it in the application's process, on its database
// handle: beside it, in a second process, both this and the application's
// refreshes fail with "database is locked", unless both open the database with
// _journal_mode=WAL and _txlock=immediate.
func (s *Service) PruneRefreshTokens(ctx context.Context) (int64, error) {
	db := s.db.WithContext(ctx)
	now := s.now()
	var total int64
	for after := uint(0); ; {
		var users []uint
		if err := db.Model(&RefreshToken{}).Distinct("user_id").
			Where("user_id > ? AND expires_at < ?", after, now.Add(-refreshTokenRetention)).
			Order("user_id").Limit(pruneUsers).Pluck("user_id", &users).Error; err != nil {
			return total, fmt.Errorf("auth: prune refresh tokens: %w", err)
		}
		for _, userID := range users {
			for deleted := int64(1); deleted > 0; total += deleted {
				err := db.Transaction(func(tx *gorm.DB) error {
					// A deleted user's rows have no writer left to order with.
					if _, err := lockUserTx(tx, userID); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
					var err error
					deleted, err = pruneRefreshTokensTx(tx, userID, now, pruneBatch)
					return err
				})
				if err != nil {
					return total, fmt.Errorf("auth: prune refresh tokens: %w", err)
				}
			}
			after = userID
		}
		if len(users) < pruneUsers {
			return total, nil
		}
	}
}

// pruneRefreshTokensTx deletes up to limit of the user's rows whose token
// expired more than refreshTokenRetention before now. tx must hold lockUserTx,
// as every writer of refresh_tokens.
//
// A row that another one names as its successor stays as long as that one, or
// the walk to a session's head would stop there (errChainUnresolved). A
// successor normally expires later than the row before it, but not when the
// refresh TTL was lowered in between.
func pruneRefreshTokensTx(tx *gorm.DB, userID uint, now time.Time, limit int) (int64, error) {
	cutoff := now.Add(-refreshTokenRetention)
	var rows []RefreshToken
	if err := tx.Select("id", "expires_at").
		Where("user_id = ? AND expires_at < ?", userID, cutoff).
		Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return 0, err
	}
	candidate := make(map[uint]bool, len(rows))
	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		// SQLite compares times as text, which can be hours off
		// (activeSessionRows): the exact cut is here.
		if row.ExpiresAt.Before(cutoff) {
			candidate[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	var before []RefreshToken
	if err := tx.Select("id", "replaced_by").
		Where("user_id = ? AND replaced_by IN ?", userID, ids).
		Find(&before).Error; err != nil {
		return 0, err
	}
	// Keeping one row keeps its successor in turn.
	for changed := true; changed; {
		changed = false
		for _, row := range before {
			if !candidate[row.ID] && candidate[*row.ReplacedBy] {
				delete(candidate, *row.ReplacedBy)
				changed = true
			}
		}
	}
	ids = ids[:0]
	for _, row := range rows {
		if candidate[row.ID] {
			ids = append(ids, row.ID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	// MySQL scans the whole table for the list when its ids are a large part of
	// the rows, index hint or not, and locks every row it passes: other users'
	// refreshes would wait for this transaction or deadlock with it. A lookup of
	// one id locks one row.
	step := len(ids)
	if tx.Name() == "mysql" { // the dialector's name
		step = 1
	}
	var deleted int64
	for chunk := range slices.Chunk(ids, step) {
		result := tx.Where("id IN ?", chunk).Delete(&RefreshToken{})
		if result.Error != nil {
			return 0, result.Error
		}
		deleted += result.RowsAffected
	}
	return deleted, nil
}
