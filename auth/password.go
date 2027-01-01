package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gombit-dev/gombit/config"
	"github.com/gombit-dev/gombit/contract"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Password reset (AUTH-2, #332). POST /auth/password/forgot mails a
// single-use reset token (onetime.go: pending until delivered, expires
// after AuthConfig.PasswordResetTTL, at most one message a minute) to an
// account's address, and answers the same whether or not the address is an
// account. POST /auth/password/reset consumes the token, sets the new
// password, and by default revokes every session of the user.

// RequestPasswordReset mails a password reset token to the account whose
// email is email. For an address that is no account it does nothing and
// returns nil. Otherwise it returns what sending returns: an error naming
// the wait when the previous reset message went out (or is going out) less
// than a minute ago, or the Mailer's error. The result tells whether email
// is an account: an endpoint must not show it (POST /auth/password/forgot
// answers before it is known).
func (s *Service) RequestPasswordReset(ctx context.Context, email string) error {
	email = normalizeEmail(email)
	if email == "" {
		return nil
	}
	user, err := findUserByEmail(s.db.WithContext(ctx), email)
	if err != nil {
		return err
	}
	if user.ID == 0 || user.Disabled() {
		return nil
	}
	err = s.sendOneTimeToken(ctx, user, oneTimeFlow{
		purpose: PurposeResetPassword,
		ttl:     s.passwordResetTTL(),
		message: s.passwordResetMessage,
	})
	if err != nil {
		return err
	}
	s.Audit(ctx, AuditEvent{Action: AuditPasswordResetRequested, TargetUserID: uintPtr(user.ID)})
	return nil
}

// ResetPassword consumes a password reset token and sets the user's
// password to password, hashed as registration hashes it (the Hasher's
// limits apply). It returns ErrInvalidToken for a token that is unknown,
// expired, used, superseded, never delivered, or issued for an address the
// user no longer has. The user's other reset tokens and their email change
// links (asked with the old password) stop working, and
// unless AuthConfig.PasswordResetKeepSessions, so do all of the user's
// sessions and refresh tokens, and the user's linked external identities
// are removed, in the same transaction.
func (s *Service) ResetPassword(ctx context.Context, raw, password string) (User, error) {
	user, err := throttleTokenUse(ctx, s, func() (User, error) { return s.consumeReset(ctx, raw, password) })
	if err == nil {
		// The owner recovered the account: neither what filled its
		// LoginPerAccount (an attack on it, likely) nor their own failures
		// from this address, with the password they forgot, hold them.
		email := normalizeEmail(user.Email)
		s.throttle.clear(ctx, accountLoginRule(s.throttle.policy, email))
		s.throttle.clear(ctx, accountAddressLoginRule(ctx, s.throttle.policy, email))
	}
	return user, err
}

func (s *Service) consumeReset(ctx context.Context, raw, password string) (User, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return User{}, errInvalidOneTimeToken
	}
	// A token that cannot work is refused before bcrypt runs, so a stream
	// of made-up (or permanently dead) tokens costs two indexed lookups
	// each, not a hash, and a database that cannot answer fails the request
	// before any hashing. The transaction below decides; this only screens.
	if ok, err := s.resetTokenMayWork(ctx, raw); err != nil {
		return User{}, err
	} else if !ok {
		return User{}, errInvalidOneTimeToken
	}
	if err := checkNewPassword(password, "password"); err != nil {
		return User{}, err
	}
	// Hashed before the transaction: bcrypt is slow, and must not run under
	// the user's lock.
	hash, err := s.hasher.Hash(password)
	if err != nil {
		return User{}, err
	}
	revoke := !s.cfg.PasswordResetKeepSessions
	var user User
	var unlinked int64
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		token, locked, now, err := s.consumeOneTimeToken(tx, raw, PurposeResetPassword)
		if err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", locked.ID).Update("password_hash", hash).Error; err != nil {
			return err
		}
		if err := voidPasswordBoundTokensTx(tx, locked.ID, token.ID, now); err != nil {
			return err
		}
		if revoke {
			if err := revokeAllTx(tx, locked.ID, now); err != nil {
				return err
			}
			// Linked identities sign in like sessions do: a reset that
			// ends the sessions (the recovery from a compromise) removes
			// them too, or an identity an intruder linked would outlive it.
			removed := tx.Where("user_id = ?", locked.ID).Delete(&IdentityLink{})
			if removed.Error != nil {
				return removed.Error
			}
			unlinked = removed.RowsAffected
		}
		locked.PasswordHash = hash
		user = locked
		return nil
	})
	if err != nil {
		return User{}, err
	}
	s.Audit(ctx, AuditEvent{Action: AuditPasswordReset, ActorUserID: uintPtr(user.ID), TargetUserID: uintPtr(user.ID), Details: details("sessions_revoked", strconv.FormatBool(revoke), "identities_unlinked", strconv.FormatInt(unlinked, 10))})
	return user, nil
}

// voidPasswordBoundTokensTx makes the links a password change outdates
// stop working: the reset links, and the email change links, asked with
// the old password (they must not outlive a reset or a change). The
// pending ones too: a message still being sent must not activate a link
// the change voided (activateToken needs used_at NULL). Zero excepts none.
func voidPasswordBoundTokensTx(tx *gorm.DB, userID, except uint, now time.Time) error {
	return voidTokensTx(tx, userID, except, now, PurposeResetPassword, PurposeChangeEmail)
}

// voidTokensTx makes every unused token of the user but except stop
// working, the pending ones included: those of purposes, or of every
// purpose when none is given. Zero excepts none.
func voidTokensTx(tx *gorm.DB, userID, except uint, now time.Time, purposes ...TokenPurpose) error {
	q := tx.Model(&OneTimeToken{}).Where("user_id = ? AND used_at IS NULL AND id <> ?", userID, except)
	if len(purposes) > 0 {
		q = q.Where("purpose IN ?", purposes)
	}
	return q.Update("used_at", now).Error
}

// resetTokenMayWork reports whether raw names a delivered, unused,
// unexpired reset token issued for the address its user has now: what
// consumeOneTimeToken will accept, short of a race. A database error is
// returned, not taken for a yes.
func (s *Service) resetTokenMayWork(ctx context.Context, raw string) (bool, error) {
	db := s.db.WithContext(ctx)
	var token OneTimeToken
	if err := db.Where("token_hash = ? AND purpose = ?", hashOpaqueToken(raw), PurposeResetPassword).Limit(1).Find(&token).Error; err != nil {
		return false, err
	}
	// Expiry on instants, here: SQLite compares times as text.
	if token.ID == 0 || token.SentAt == nil || token.UsedAt != nil || !s.now().Before(token.ExpiresAt) {
		return false, nil
	}
	var user User
	if err := db.Select("id", "email").Where("id = ?", token.UserID).Limit(1).Find(&user).Error; err != nil {
		return false, err
	}
	return user.ID != 0 && user.Email == token.Email, nil
}

// requestPasswordResetInBackground hands RequestPasswordReset to the
// Service's background runner (background.go), so the answer is the same,
// and as fast, for an account and for an address that is none. The task
// keeps the request's values (its id, client address, for the audit event)
// but runs under the runner's deadline and shutdown; its outcome is logged,
// never answered. It returns a backgroundBusyError when the runner did not
// admit it (its admission bucket empty, or the Service closed): decided
// before the lookup, from request arrivals alone, so it is the same for any
// address, and does not depend on how long earlier requests' work runs.
func (s *Service) requestPasswordResetInBackground(ctx context.Context, email string) error {
	// Throttled by client address only, before the lookup: the answer
	// stays the same for any email.
	res, err := s.throttle.reserve(ctx, throttleRule{name: "PasswordResetPerAddress", limit: s.throttle.policy.PasswordResetPerAddress, subject: requestAddress(ctx)})
	if err != nil {
		return err
	}
	err = s.background.submit(ctx, func(ctx context.Context) {
		err := s.RequestPasswordReset(ctx, email)
		var tooSoon resendTooSoonError
		switch {
		case err == nil, errors.As(err, &tooSoon), errors.Is(err, errAccountDisabled):
		case errors.Is(err, ErrNoMailer):
			// framework.New warned about it at startup.
		default:
			s.logger.Warn("auth: send a password reset message", zap.Error(err))
		}
	})
	if errors.Is(err, errBackgroundDiscarded) {
		// Admitted, then dropped before the lookup: answered as admitted, so
		// the answer stays the same for any address.
		s.logger.Warn("auth: a password reset request was discarded", zap.Error(err))
		return nil
	}
	if err != nil {
		res.refund() // not admitted: the client is told to come back
	}
	return err
}

func (s *Service) passwordResetTTL() time.Duration {
	if s.cfg.PasswordResetTTL > 0 {
		return s.cfg.PasswordResetTTL
	}
	return config.DefaultPasswordResetTTL
}

func (s *Service) passwordResetMessage(token OneTimeToken, raw string) Message {
	return linkMessage(token, raw, linkTemplate{
		kind:        MessageResetPassword,
		subject:     "Reset your password",
		url:         s.cfg.PasswordResetURL,
		placeholder: config.PasswordResetURLToken,
		withURL:     "Set a new password for your account:",
		withRaw:     "Set a new password for your account with this code:",
	})
}

type authPasswordForgotBody struct {
	Email string `json:"email" minLength:"1" maxLength:"255" format:"email" example:"ada@example.com" doc:"The account's email"`
}

type passwordForgotInput struct {
	Body authPasswordForgotBody
}

// authPasswordResetRequested is named for its schema, like AuthSession.
type authPasswordResetRequested struct {
	Accepted bool `json:"accepted" example:"true" doc:"Always true: the answer does not say whether the email is an account"`
}

type passwordForgotOutput struct {
	Body contract.Data[authPasswordResetRequested]
}

type authPasswordResetBody struct {
	Token    string `json:"token" minLength:"1" maxLength:"128" example:"9f2c..." doc:"The token from the password reset message"`
	Password string `json:"password" minLength:"8" maxLength:"72" example:"correct-horse" doc:"The new password"`
}

type passwordResetInput struct {
	Body authPasswordResetBody
}

// authPasswordResetResult is named for its schema, like AuthSession.
type authPasswordResetResult struct {
	OK bool `json:"ok" example:"true"`
	// SessionsRevoked reports whether the reset signed the user out
	// everywhere (AuthConfig.PasswordResetKeepSessions false).
	SessionsRevoked bool `json:"sessions_revoked" example:"true" doc:"True when every session of the user was revoked: sign in again with the new password"`
}

type passwordResetOutput struct {
	Body contract.Data[authPasswordResetResult]
}

type cookiePasswordResetOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      contract.Data[authPasswordResetResult]
}

func registerPasswordResetRoutes(api huma.API, svc *Service, prefix string, cookieMode bool) {
	forgotPath := prefix + "/auth/password/forgot"
	huma.Register(api, withRequestInfo(huma.Operation{
		OperationID:   "auth-request-password-reset",
		Method:        http.MethodPost,
		Path:          forgotPath,
		Summary:       "Mail a password reset link to an account",
		Description:   "202 with the same body whether or not the email is an account, answered before that is known: the message is sent in the background. 503 (Retry-After) when the server is taking no more reset requests for now, decided from request arrivals alone, also before the lookup. 429 (Retry-After) when this client address asked too often, also before the lookup. At most one message a minute per account; the link works once, until it expires.",
		Tags:          []string{"Auth"},
		DefaultStatus: http.StatusAccepted,
		Errors:        []int{http.StatusTooManyRequests, http.StatusServiceUnavailable},
	}), svc.forgotPassword)
	declareRetryAfter(api, forgotPath, http.StatusServiceUnavailable, "Seconds until the server takes a password reset request again")
	declareRetryAfter(api, forgotPath, http.StatusTooManyRequests, throttleRetryAfterDoc)

	reset := withRequestInfo(huma.Operation{
		OperationID: "auth-reset-password",
		Method:      http.MethodPost,
		Path:        prefix + "/auth/password/reset",
		Summary:     "Set a new password with the token from a reset message",
		Description: "Consumes the token: it works once. Revokes every session of the user unless the app keeps them. An unknown, expired, used or superseded token, or one sent to an address the user no longer has, is a 422 on token. Too many invalid tokens from one client address is a 429 (Retry-After).",
		Tags:        []string{"Auth"},
		Errors:      []int{http.StatusTooManyRequests},
	})
	if cookieMode {
		huma.Register(api, reset, svc.resetPasswordCookie)
	} else {
		huma.Register(api, reset, svc.resetPassword)
	}
	declareRetryAfter(api, reset.Path, http.StatusTooManyRequests, throttleRetryAfterDoc)
}

func (s *Service) forgotPassword(ctx context.Context, input *passwordForgotInput) (*passwordForgotOutput, error) {
	if err := s.requestPasswordResetInBackground(ctx, input.Body.Email); err != nil {
		return nil, mapServiceError(ctx, err)
	}
	return &passwordForgotOutput{Body: contract.Data[authPasswordResetRequested]{Data: authPasswordResetRequested{Accepted: true}}}, nil
}

func (s *Service) resetPassword(ctx context.Context, input *passwordResetInput) (*passwordResetOutput, error) {
	if _, err := s.ResetPassword(ctx, input.Body.Token, input.Body.Password); err != nil {
		return nil, mapServiceError(ctx, err)
	}
	return &passwordResetOutput{Body: contract.Data[authPasswordResetResult]{Data: s.passwordResetResult()}}, nil
}

// resetPasswordCookie also clears the browser's session cookies when the
// reset revoked the sessions: the session they name has ended. With the
// sessions kept, the browser keeps its own.
func (s *Service) resetPasswordCookie(ctx context.Context, input *passwordResetInput) (*cookiePasswordResetOutput, error) {
	if _, err := s.ResetPassword(ctx, input.Body.Token, input.Body.Password); err != nil {
		return nil, mapServiceError(ctx, err)
	}
	out := &cookiePasswordResetOutput{Body: contract.Data[authPasswordResetResult]{Data: s.passwordResetResult()}}
	if !s.cfg.PasswordResetKeepSessions {
		out.SetCookie = s.expiredSessionCookies()
	}
	return out, nil
}

func (s *Service) passwordResetResult() authPasswordResetResult {
	return authPasswordResetResult{OK: true, SessionsRevoked: !s.cfg.PasswordResetKeepSessions}
}
