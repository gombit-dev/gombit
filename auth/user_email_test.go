package auth_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/database"
)

func TestUserEmailWrites(t *testing.T) {
	runUserEmailWrites(t, openSQLite(t))
}

// runUserEmailWrites checks that a user whose email the app's own GORM code
// wrote in another case, or with a space, can sign in and reset the password,
// and that nobody else can register the address.
func runUserEmailWrites(t *testing.T, db *database.DB) {
	t.Helper()
	e := newThrottleEnv(t, db, nil)
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	email := func() string { // as typed, for example in an import
		n++
		return fmt.Sprintf(" Ada.Lovelace-%d-%d@Example.com ", n, time.Now().UnixNano())
	}
	// existing makes a user to update.
	existing := func(t *testing.T) auth.User {
		t.Helper()
		user := auth.User{Email: "old-" + strings.ToLower(strings.TrimSpace(email())), PasswordHash: string(hash)}
		if err := db.Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		return user
	}
	type emailAddress string
	type patch struct {
		Email     *string
		UpdatedAt time.Time
	}

	for name, write := range map[string]func(t *testing.T, email string) error{
		"create": func(_ *testing.T, email string) error {
			user := auth.User{Email: email, PasswordHash: string(hash)}
			err := db.Create(&user).Error
			if user.Email == email {
				return errors.New("the created user keeps an email that is not the stored one")
			}
			return err
		},
		"create from a pointer to a pointer": func(_ *testing.T, email string) error {
			user := &auth.User{Email: email, PasswordHash: string(hash)}
			return db.Create(&user).Error
		},
		"create several": func(_ *testing.T, address string) error {
			return db.Create([]*auth.User{{Email: email(), PasswordHash: string(hash)}, {Email: address, PasswordHash: string(hash)}}).Error
		},
		"create in batches": func(_ *testing.T, address string) error {
			users := []auth.User{{Email: email(), PasswordHash: string(hash)}, {Email: email(), PasswordHash: string(hash)}, {Email: address, PasswordHash: string(hash)}}
			return db.CreateInBatches(&users, 2).Error
		},
		"save a new user": func(_ *testing.T, email string) error {
			return db.Save(&auth.User{Email: email, PasswordHash: string(hash)}).Error
		},
		"save": func(t *testing.T, email string) error {
			user := existing(t)
			user.Email = email
			return db.Save(&user).Error
		},
		"update a column": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Update("email", email).Error
		},
		"update by a condition": func(t *testing.T, email string) error {
			return db.Model(&auth.User{}).Where("id = ?", existing(t).ID).Update("Email", email).Error
		},
		"update a model that is not a pointer": func(t *testing.T, email string) error {
			return db.Model(auth.User{ID: existing(t).ID}).Update("email", email).Error
		},
		"updates from a map": func(t *testing.T, email string) error {
			user := existing(t)
			values := map[string]any{"email": &email, "is_superuser": false}
			err := db.Model(&user).Updates(values).Error
			if values["email"] != &email {
				return errors.New("the caller's map was changed")
			}
			return err
		},
		"updates from a struct": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Updates(auth.User{Email: email}).Error
		},
		"updates from a pointer": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Select("*").Omit("CreatedAt").Updates(&auth.User{ID: user.ID, Email: email, PasswordHash: string(hash)}).Error
		},
		"updates without a model": func(t *testing.T, email string) error {
			return db.Updates(auth.User{ID: existing(t).ID, Email: email}).Error
		},
		"updates from another struct": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Updates(patch{Email: &email}).Error
		},
		"update to a named string": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Update("email", emailAddress(email)).Error
		},
		"updates from a struct with a named string": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Updates(struct{ Email emailAddress }{emailAddress(email)}).Error
		},
		"update to a sql.NullString": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Update("email", sql.NullString{String: email, Valid: true}).Error
		},
		"updates from a struct with a sql.NullString": func(t *testing.T, email string) error {
			user := existing(t)
			return db.Model(&user).Updates(struct{ Email sql.NullString }{sql.NullString{String: email, Valid: true}}).Error
		},
	} {
		t.Run("email written by "+name, func(t *testing.T) {
			ctx := auth.ContextWithAddress(context.Background(), fmt.Sprintf("2001:db8:%x::1", n+1))
			address := email()
			if err := write(t, address); err != nil {
				t.Fatal(err)
			}
			normalized := strings.ToLower(strings.TrimSpace(address))
			for _, typed := range []string{address, normalized} {
				user, err := e.svc.Authenticate(ctx, typed, testPassword)
				if err != nil {
					t.Fatalf("sign-in as %q = %v", typed, err)
				}
				if user.Email != normalized {
					t.Errorf("stored email = %q, want %q", user.Email, normalized)
				}
			}
			e.mail.Reset()
			if err := e.svc.RequestPasswordReset(ctx, address); err != nil {
				t.Fatal(err)
			}
			if len(e.mail.Messages()) != 1 {
				t.Errorf("a reset for %q mailed %+v", address, e.mail.Messages())
			}
			if _, err := e.svc.Register(ctx, normalized, "another-horse"); !errors.Is(err, auth.ErrEmailTaken) {
				t.Errorf("registering the address again = %v, want ErrEmailTaken", err)
			}
		})
	}

	t.Run("an update without the email leaves it", func(t *testing.T) {
		user := existing(t)
		want := user.Email
		for name, err := range map[string]error{
			"map":          db.Model(&user).Updates(map[string]any{"is_superuser": true}).Error,
			"struct":       db.Model(&user).Updates(auth.User{IsSuperuser: true}).Error,
			"other struct": db.Model(&user).Updates(struct{ IsSuperuser bool }{true}).Error,
			"nil pointer":  db.Model(&user).Updates(patch{UpdatedAt: time.Now()}).Error,
			"no value":     db.Model(&user).Updates(struct{ Email sql.NullString }{}).Error,
			"expression":   db.Model(&user).Update("email", gorm.Expr("LOWER(email)")).Error,
		} {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		var stored auth.User
		if err := db.First(&stored, user.ID).Error; err != nil || stored.Email != want || !stored.IsSuperuser {
			t.Errorf("stored = %+v, %v; want the email %q", stored, err, want)
		}
	})
}
