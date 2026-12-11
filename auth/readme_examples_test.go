package auth_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/auth"
	"github.com/gombit-dev/gombit/auth/authtest"
	"github.com/gombit-dev/gombit/config"
)

var (
	mfaCurrentPasswordRE = regexp.MustCompile(`current_password":"([^"]+)"`)
	mfaLoginRE           = regexp.MustCompile(`"email":"([^"]+)","password":"([^"]+)"`)
)

// readmeMFASection is examples/auth/README.md's "Multi-factor authentication"
// section, so the test below runs the credentials the README currently
// documents there, not a copy of them that could drift from the doc.
func readmeMFASection(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "examples", "auth", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	start := strings.Index(doc, "## Multi-factor authentication")
	if start < 0 {
		t.Fatal("examples/auth/README.md has no Multi-factor authentication section")
	}
	doc = doc[start:]
	if end := strings.Index(doc[1:], "\n## "); end >= 0 {
		doc = doc[:end+1]
	}
	return doc
}

// TestMFAREADMESectionAfterPasswordAndEmailChange runs examples/auth/README.md's
// Password change, Email change and Multi-factor authentication sections in
// the order the README presents them, using the MFA section's own commands
// for the enrollment password and the login credentials. The sections chain:
// by the MFA section, the Password change section has changed the password
// and the Email change section has changed the address, so the MFA section's
// commands must use the credentials current at that point, not the ones from
// before either change (gombit-dev/gombit#743).
func TestMFAREADMESectionAfterPasswordAndEmailChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mail := &authtest.Mailer{}
	db := openSQLite(t)
	app := newVerificationApp(t, db, config.AuthModeJWT, mail, config.EnvironmentTest)

	section := readmeMFASection(t)
	enrollMatch := mfaCurrentPasswordRE.FindStringSubmatch(section)
	if enrollMatch == nil {
		t.Fatal("no current_password in the MFA section")
	}
	loginMatch := mfaLoginRE.FindStringSubmatch(section)
	if loginMatch == nil {
		t.Fatal("no email/password login in the MFA section")
	}
	enrollPassword, loginEmail, loginPassword := enrollMatch[1], loginMatch[1], loginMatch[2]

	const (
		email       = "ada@example.com"
		newEmail    = "ada@new.example.com"
		password    = "correct-horse"
		newPassword = "correct-horse-3"
	)
	registerUser(t, app, email, password)
	pair := loginUser(t, app, email, password)

	// Password change section: correct-horse -> correct-horse-3.
	rec := bearerPost(app, "/api/v1/auth/password/change", pair.AccessToken, `{"current_password":"`+password+`","new_password":"`+newPassword+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("password change = %d %s", rec.Code, rec.Body.String())
	}

	// Email change section: ada@example.com -> ada@new.example.com.
	rec = bearerPost(app, "/api/v1/auth/email/change", pair.AccessToken, `{"current_password":"`+newPassword+`","new_email":"`+newEmail+`"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("email change request = %d %s", rec.Code, rec.Body.String())
	}
	msg, ok := mail.Last(newEmail)
	if !ok {
		t.Fatal("no confirmation mail to the new address")
	}
	rec = bearerPost(app, "/api/v1/auth/email/change/confirm", "", `{"token":"`+msg.Token+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("email change confirm = %d %s", rec.Code, rec.Body.String())
	}

	// The MFA section's enrollment command, with the current_password it
	// currently documents.
	enroll := bearerPost(app, "/api/v1/auth/mfa/totp", pair.AccessToken, `{"current_password":"`+enrollPassword+`"}`)
	if enroll.Code != http.StatusOK {
		t.Fatalf("examples/auth/README.md's MFA enrollment command, run after its Password change and Email change sections, = %d %s, want 200", enroll.Code, enroll.Body.String())
	}

	// Confirm the enrollment (its own code from the app, not a README
	// credential) so the account actually requires a code, as the rest of
	// the section's commands assume.
	var enrollment dataBody[struct {
		Secret string `json:"secret"`
	}]
	if err := json.Unmarshal(enroll.Body.Bytes(), &enrollment); err != nil || enrollment.Data.Secret == "" {
		t.Fatalf("enroll body = %s", enroll.Body.String())
	}
	confirm := bearerPost(app, "/api/v1/auth/mfa/totp/confirm", pair.AccessToken, `{"mfa_code":"`+auth.TOTPCode(enrollment.Data.Secret, time.Now())+`"}`)
	if confirm.Code != http.StatusOK {
		t.Fatalf("mfa confirm = %d %s", confirm.Code, confirm.Body.String())
	}

	// The MFA section's login command, with the email and password it
	// currently documents.
	login := bearerPost(app, "/api/v1/auth/login", "", `{"email":"`+loginEmail+`","password":"`+loginPassword+`"}`)
	if login.Code != http.StatusUnprocessableEntity || !strings.Contains(login.Body.String(), "mfa_code") {
		t.Fatalf("examples/auth/README.md's MFA login command = %d %s, want a 422 naming mfa_code", login.Code, login.Body.String())
	}
}
