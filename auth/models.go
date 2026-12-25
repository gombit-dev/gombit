package auth

import (
	"database/sql/driver"
	"errors"
	"maps"
	"reflect"
	"time"

	"gorm.io/gorm"
)

// User is the auth identity. IsSuperuser bypasses every permission check;
// regular users receive permissions directly or through groups.
type User struct {
	ID uint `gorm:"primaryKey"`
	// Email is lowercase, with no space around it: the form that sign-in looks
	// up. A write through GORM puts it in that form (BeforeSave). One that
	// skips GORM's hooks (SQL, UpdateColumn, Create from a map) must do it
	// itself: on PostgreSQL and SQLite such a user could not sign in.
	Email        string `gorm:"uniqueIndex;size:255;not null"`
	PasswordHash string `gorm:"not null"`
	IsSuperuser  bool   `gorm:"not null;default:false"`
	// DisabledAt is when the account was disabled (Service.DisableUser);
	// nil while it is active. A disabled user cannot sign in, and no
	// credential issued to it works: its sessions were revoked, its links
	// voided, and every check refuses it.
	DisabledAt *time.Time
	// mfaGate is what AuthenticateMFA saw of the second factor, on the
	// snapshot it returns (never stored): the session start re-checks it
	// under the user's lock.
	mfaGate mfaGate
	// EmailVerifiedAt is when the user proved they own VerifiedEmail (POST
	// /auth/verify-email); nil while no address is verified. A superuser
	// created by gombit createsuperuser starts verified.
	EmailVerifiedAt *time.Time
	// VerifiedEmail is the address that proof was for. The verification
	// holds only while it is Email: changing Email, by any path (an update
	// through GORM, the admin), makes the user unverified until the new
	// address is proven.
	VerifiedEmail string       `gorm:"size:255;not null;default:''"`
	Groups        []Group      `gorm:"many2many:auth_user_groups;"`
	Permissions   []Permission `gorm:"many2many:auth_user_permissions;"`
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// EmailVerified reports whether the user has verified their current email:
// a verification exists, and it is for the address the user has now.
func (u User) EmailVerified() bool {
	return u.EmailVerifiedAt != nil && u.VerifiedEmail != "" && normalizeEmail(u.VerifiedEmail) == normalizeEmail(u.Email)
}

// BeforeSave normalizes the email that a GORM create, save or update writes. In
// an update, the values are in the statement's Dest, which need not be u.
//
// The receiver is a value because GORM refuses, for a model with a pointer
// one, an update whose model is not addressable: db.Updates(User{...}).
func (u User) BeforeSave(tx *gorm.DB) error {
	stmt := tx.Statement
	email := stmt.Schema.LookUpField("Email")
	if email == nil {
		return nil
	}
	dest := reflect.ValueOf(stmt.Dest)
	for dest.Kind() == reflect.Pointer {
		dest = dest.Elem()
	}
	if dest.Kind() == reflect.Slice || dest.Kind() == reflect.Array {
		dest = reflect.Indirect(dest.Index(stmt.CurDestIndex))
	}
	switch dest.Kind() {
	case reflect.Map:
		values, ok := dest.Interface().(map[string]any)
		if !ok {
			return nil
		}
		// The caller's map is not changed: it may be shared.
		values = maps.Clone(values)
		for name, value := range values {
			if stmt.Schema.LookUpField(name) == email {
				if normalized, changed := normalizeEmailValue(value); changed {
					values[name] = normalized
				}
			}
		}
		stmt.Dest = values
	case reflect.Struct:
		// An update may take its values from another struct type.
		if dest.Type() != stmt.Schema.ModelType {
			other := &gorm.Statement{DB: stmt.DB}
			if err := other.Parse(stmt.Dest); err != nil {
				return nil // GORM reports it
			}
			if email = other.Schema.LookUpField(email.DBName); email == nil {
				return nil
			}
		}
		value, _ := email.ValueOf(stmt.Context, dest)
		normalized, changed := normalizeEmailValue(value)
		if !changed {
			return nil
		}
		if !dest.CanAddr() {
			writable := reflect.New(dest.Type())
			writable.Elem().Set(dest)
			stmt.Dest, dest = writable.Interface(), writable.Elem()
		}
		return email.Set(stmt.Context, dest, normalized)
	}
	return nil
}

// normalizeEmailValue normalizes an email in a GORM write, and reports whether
// that changed it. The email may be of any string type, or in a wrapper such as
// sql.NullString. Anything else, such as a SQL expression, is left.
func normalizeEmailValue(value any) (string, bool) {
	v := reflect.Indirect(reflect.ValueOf(value))
	if v.IsValid() && v.Kind() != reflect.String {
		if valuer, ok := v.Interface().(driver.Valuer); ok {
			stored, err := valuer.Value()
			if err != nil {
				return "", false // the write reports it
			}
			v = reflect.ValueOf(stored)
		}
	}
	if v.Kind() != reflect.String {
		return "", false
	}
	normalized := normalizeEmail(v.String())
	return normalized, normalized != v.String()
}

// Disabled reports whether the account is disabled (DisabledAt).
func (u User) Disabled() bool { return u.DisabledAt != nil }

// Group collects permissions that can be assigned to users.
type Group struct {
	ID          uint         `gorm:"primaryKey"`
	Name        string       `gorm:"uniqueIndex;not null;size:100"`
	Permissions []Permission `gorm:"many2many:auth_group_permissions;"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Permission is a stable authorization key, such as admin.widgets.view.
type Permission struct {
	ID          uint   `gorm:"primaryKey"`
	Key         string `gorm:"column:permission_key;uniqueIndex;not null;size:120"` // not "key": reserved in MySQL
	Description string `gorm:"size:255"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// RefreshToken is a hashed, rotating refresh credential. A login writes the
// first row of a session; each rotation revokes the row and writes its
// successor (ReplacedBy), with the same SessionID.
type RefreshToken struct {
	ID         uint       `gorm:"primaryKey"`
	UserID     uint       `gorm:"index;not null"`
	TokenHash  string     `gorm:"uniqueIndex;size:64;not null"`
	ExpiresAt  time.Time  `gorm:"index;not null"`
	RevokedAt  *time.Time `gorm:"index"`
	ReplacedBy *uint
	// SessionID is the session's identifier: random, set by the login and
	// carried to every rotation's successor, and the id the sessions API
	// shows (AUTH-11). Rows written before the column existed, or by a binary
	// from before it, have none; such a row is identified by an HMAC of its
	// row id (Service.sessionIDOf), which its next rotation stores as the
	// successor's SessionID. An index for finding a session's head:
	// ReplacedBy stays the chain's truth.
	SessionID string `gorm:"size:32;index"`
	// UserAgent, ClientAddress and Location describe the device that
	// started the session (AUTH-12): the sign-in request's User-Agent, its
	// client address as config.AuthConfig.SessionClientAddress keeps it
	// (its network by default), and what the application's SessionLocator
	// named. The login sets them and rotation copies them; empty when
	// unknown, and on rows from before the columns existed.
	UserAgent     string `gorm:"size:255"`
	ClientAddress string `gorm:"size:64"`
	Location      string `gorm:"size:128"`
	CreatedAt     time.Time
}

// TokenPurpose is what a OneTimeToken is for.
type TokenPurpose string

const (
	// PurposeVerifyEmail proves the user owns the token's email (AUTH-1).
	PurposeVerifyEmail TokenPurpose = "verify_email"
	// PurposeResetPassword lets the holder set a new password (AUTH-2).
	PurposeResetPassword TokenPurpose = "reset_password"
	// PurposeChangeEmail proves the user owns the new address they asked to
	// change their email to (AUTH-4).
	PurposeChangeEmail TokenPurpose = "change_email"
)

// OneTimeToken is a hashed, expiring, single-use token the account
// lifecycle mails to a user: email verification (AUTH-1), and the reset and
// change flows that build on it. The raw token exists only in the message;
// the row keeps its SHA-256. Email is the address it was mailed to, the one
// it proves; FromEmail is the user's email when it was issued (the same for
// every purpose but an email change, whose token goes to the new address).
// A token works only while the user's email is FromEmail: a check that
// holds again if the email is written back to it. Only ConfirmEmailChange
// (which voids the user's other tokens) and the password flows (which void
// the reset and change links) stop tokens for good; an Email written by
// another path (an app's own update) is guarded by this check alone.
//
// A token is pending until the message carrying it was delivered to the
// Mailer (SentAt): a pending token does not work. Delivery activates it and
// supersedes the user's earlier tokens for the purpose in one transaction,
// so no failure leaves an undelivered token working, or two delivered ones.
type OneTimeToken struct {
	ID        uint         `gorm:"primaryKey"`
	UserID    uint         `gorm:"not null;index:idx_auth_one_time_tokens_user_purpose,priority:1"`
	Purpose   TokenPurpose `gorm:"size:32;not null;index:idx_auth_one_time_tokens_user_purpose,priority:2"`
	TokenHash string       `gorm:"uniqueIndex;size:64;not null"`
	Email     string       `gorm:"size:255;not null"`
	FromEmail string       `gorm:"size:255;not null;default:''"`
	ExpiresAt time.Time    `gorm:"index;not null"`
	// SentAt is when the message carrying the token was delivered to the
	// Mailer; nil while it is pending.
	SentAt *time.Time
	// UsedAt is when the token was consumed, or superseded by a newer one
	// for the same purpose; nil while it can still be used.
	UsedAt    *time.Time
	CreatedAt time.Time
}

// TableName keeps the table in the auth_ namespace.
func (OneTimeToken) TableName() string { return "auth_one_time_tokens" }

// Models returns GORM models for Atlas / AutoMigrate.
func Models() []any {
	return []any{&User{}, &RefreshToken{}, &Group{}, &Permission{}, &OneTimeToken{}, &AuditEvent{}, &TOTPFactor{}, &RecoveryCode{}, &IdentityLink{}}
}

// Migrate creates the auth identity, token, group, permission, one-time
// token and audit tables.
func Migrate(db *gorm.DB) error {
	if db == nil {
		return errors.New("auth: nil database")
	}
	return db.AutoMigrate(Models()...)
}
