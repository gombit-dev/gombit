package auth

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
)

var (
	errPasswordRequired   = errors.New("password is required")
	errPasswordTooLong    = errors.New("password must be at most 72 bytes")
	errPasswordTooShort   = errors.New("password must be at least 8 characters")
	errInvalidCredentials = errors.New("invalid email or password")
	errEmailTaken         = errors.New("email already registered")
	errUserNotFound       = errors.New("user not found")
	errAccountDisabled    = errors.New("auth: the account is disabled")
	errRefreshReuse       = errors.New("refresh token reuse detected")
	// errRotationRaced is a rotation that lost to another rotation of its
	// token, which gave the token a successor. It lost the compare-and-swap
	// to a rotation of the same token that another instance ran (one
	// instance joins its concurrent callers of a token to one rotation), or
	// it found the token expired and already given a successor, or it found
	// the token rotated within config.AuthConfig.RefreshReuseGrace with its
	// successor still live (another tab's refresh a round trip late, #459).
	// It is an invalid refresh token, a 401; refreshCookie leaves the
	// cookies alone for it, because the winning rotation's response sets the
	// session's new ones in the same browser. A token revoked with no
	// successor (logout, a session revocation, the reuse cascade) is a plain
	// errInvalidRefreshToken, even when the revocation won the
	// compare-and-swap.
	errRotationRaced = fmt.Errorf("%w: rotated concurrently", errInvalidRefreshToken)
)

// ErrEmailTaken is the exported form of errEmailTaken. Register and
// CreateSuperuser return it (wrapped) so callers such as gombit
// createsuperuser can detect duplicates with errors.Is without a second
// uniqueness check.
var ErrEmailTaken = errEmailTaken

// ErrAccountDisabled is the error of an operation of a disabled account
// (User.Disabled): a login with the right password, a session start, a
// message, a password change.
var ErrAccountDisabled = errAccountDisabled

// ErrInvalidCredentials is the client-side failure of a login: a 401.
// Authenticate returns it for an unknown email or a wrong password; Login
// and IssueTokens also for a password changed, or an account deleted,
// between the password check and the session; Register and CreateSuperuser
// for an empty email. Authenticate, Login and IssueTokens also return
// ErrAccountDisabled for a disabled account (a 403), and Authenticate and
// Login (not IssueTokens, which checks no password) a *ThrottleError
// (errors.Is ErrTooManyAttempts, a 429) past a login throttle; any other
// error they return is a server failure (the database's, for one), not a
// credential problem, and answers a 500 (#460). Register and
// CreateSuperuser also return ErrEmailTaken (a 409) and CheckNewAccount's
// refusals, ErrInvalidEmail and a PasswordPolicyError on "password" (a
// 422), and Register a *ThrottleError (a 429) past its throttle.
var ErrInvalidCredentials = errInvalidCredentials

// ErrInvalidAccessToken is the error ParseAccess returns for an access token
// that is malformed, expired, or whose session has ended: a 401. Any other
// error is a server failure loading the user or the session (#460).
var ErrInvalidAccessToken = errInvalidAccessToken

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// findUserByEmail loads the user whose email is email (normalized), exactly:
// the indexed lookup may match more on a database whose collation folds
// (MySQL's default, utf8mb4_0900_ai_ci, ignores zero-width characters and
// accents, and folds fullwidth letters), and a spelling the database folds
// is another email to everything else (the throttles count it as one). The
// unique index holds one row per folded email, so the check decides. Every
// write through GORM stores the email normalized (User.BeforeSave). A row
// that SQL wrote as "Ada@Example.com" is found only on a database that folds
// case, and there it is still its account, so the check normalizes the stored
// email too. A user of ID 0 is no account.
func findUserByEmail(db *gorm.DB, email string) (User, error) {
	var user User
	if err := db.Where("email = ?", email).Limit(1).Find(&user).Error; err != nil {
		return User{}, err
	}
	if normalizeEmail(user.Email) != email {
		return User{}, nil
	}
	return user, nil
}

// maxEmailLength is the users.email column's size, in characters.
const maxEmailLength = 255

// validEmail reports whether email is a bare RFC 5322 address (no display
// name, nothing around it) that fits the email column: what the routes'
// format:"email" and maxLength check, so a Go caller of the service gets
// the same answer as the API, on every database.
func validEmail(email string) bool {
	if email == "" || utf8.RuneCountInString(email) > maxEmailLength {
		return false
	}
	addr, err := mail.ParseAddress(email)
	return err == nil && addr.Name == "" && addr.Address == email
}
