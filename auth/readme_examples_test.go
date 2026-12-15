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

var curlBodyRE = regexp.MustCompile(`-d '([^']*)'`)

// readme returns examples/auth/README.md, so the test below runs the
// commands the README currently documents, not a copy of them that could
// drift from the doc.
func readme(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "examples", "auth", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sectionBodies returns, in order, the JSON bodies of the single-quoted
// curl -d arguments in the "## "+heading section of doc (up to the next
// "## "), failing if there are fewer than want.
func sectionBodies(t *testing.T, doc, heading string, want int) []string {
	t.Helper()
	start := strings.Index(doc, heading)
	if start < 0 {
		t.Fatalf("examples/auth/README.md has no %q section", heading)
	}
	section := doc[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	matches := curlBodyRE.FindAllStringSubmatch(section, -1)
	if len(matches) < want {
		t.Fatalf("%q section has %d curl -d bodies, want at least %d", heading, len(matches), want)
	}
	bodies := make([]string, len(matches))
	for i, m := range matches {
		bodies[i] = m[1]
	}
	return bodies
}

// withCode fills in one "<...code from the app>" placeholder in a README
// request body with a real TOTP code for secret, the way a reader would
// type a code from their authenticator.
func withCode(body, placeholder, secret string, at time.Time) string {
	return strings.Replace(body, placeholder, auth.TOTPCode(secret, at), 1)
}

// TestMFAREADMESectionAfterPasswordAndEmailChange runs examples/auth/README.md's
// register, Password reset, Password change, Email change and Multi-factor
// authentication sections in the order the README presents them, replaying
// each section's own request bodies rather than a copy of them that could
// drift from the doc. By the MFA section the password has changed twice
// (register -> reset -> change) and the address once (the email change);
// the section's commands must use the credentials current at that point,
// not the ones from before any of that (gombit-dev/gombit#743).
func TestMFAREADMESectionAfterPasswordAndEmailChange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mail := &authtest.Mailer{}
	db := openSQLite(t)
	app := newVerificationApp(t, db, config.AuthModeJWT, mail, config.EnvironmentTest)

	doc := readme(t)

	// E2E section: register.
	e2e := sectionBodies(t, doc, "## E2E (D10 envelopes)", 1)
	if rec := postJSON(t, app, "/api/v1/auth/register", e2e[0]); rec.Code != http.StatusOK {
		t.Fatalf("README register command = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Password reset section: forgot, then reset to correct-horse-2.
	reset := sectionBodies(t, doc, "## Password reset", 2)
	forgot := postJSON(t, app, "/api/v1/auth/password/forgot", reset[0])
	if forgot.Code != http.StatusAccepted {
		t.Fatalf("README password forgot command = %d %s, want 202", forgot.Code, forgot.Body.String())
	}
	var forgotBody struct {
		Email string `json:"email"`
	}
	if err := json.Unmarshal([]byte(reset[0]), &forgotBody); err != nil {
		t.Fatalf("decode forgot body %s: %v", reset[0], err)
	}
	// requestPasswordResetInBackground answers before the message is sent
	// and its token activated: wait for both, as awaitResetLink's other
	// callers do.
	resetMsg := awaitResetLink(t, db, mail, forgotBody.Email)
	resetBody := strings.Replace(reset[1], "<token from the log>", resetMsg.Token, 1)
	if rec := postJSON(t, app, "/api/v1/auth/password/reset", resetBody); rec.Code != http.StatusOK {
		t.Fatalf("README password reset command = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Password change section: log in with the reset password, then change
	// it to the password the rest of the walkthrough uses.
	change := sectionBodies(t, doc, "## Password change", 2)
	loginAfterReset := postJSON(t, app, "/api/v1/auth/login", change[0])
	if loginAfterReset.Code != http.StatusOK {
		t.Fatalf("README login command (after password reset) = %d %s, want 200", loginAfterReset.Code, loginAfterReset.Body.String())
	}
	var pair dataBody[tokenPair]
	if err := json.Unmarshal(loginAfterReset.Body.Bytes(), &pair); err != nil {
		t.Fatalf("decode login %s: %v", loginAfterReset.Body.String(), err)
	}
	access := pair.Data.AccessToken
	if rec := bearerPost(app, "/api/v1/auth/password/change", access, change[1]); rec.Code != http.StatusOK {
		t.Fatalf("README password change command = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Email change section: the password change leaves this session signed in.
	emailChange := sectionBodies(t, doc, "## Email change", 2)
	changeRequest := bearerPost(app, "/api/v1/auth/email/change", access, emailChange[0])
	if changeRequest.Code != http.StatusAccepted {
		t.Fatalf("README email change command = %d %s, want 202", changeRequest.Code, changeRequest.Body.String())
	}
	var changeRequestBody struct {
		NewEmail string `json:"new_email"`
	}
	if err := json.Unmarshal([]byte(emailChange[0]), &changeRequestBody); err != nil {
		t.Fatalf("decode email change body %s: %v", emailChange[0], err)
	}
	emailMsg, ok := mail.Last(changeRequestBody.NewEmail)
	if !ok {
		t.Fatal("no email change confirmation mail")
	}
	confirmEmailBody := strings.Replace(emailChange[1], "<token from the log>", emailMsg.Token, 1)
	if rec := postJSON(t, app, "/api/v1/auth/email/change/confirm", confirmEmailBody); rec.Code != http.StatusOK {
		t.Fatalf("README email change confirm command = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Multi-factor authentication section: enroll, confirm, then both logins.
	mfa := sectionBodies(t, doc, "## Multi-factor authentication", 4)
	enroll := bearerPost(app, "/api/v1/auth/mfa/totp", access, mfa[0])
	if enroll.Code != http.StatusOK {
		t.Fatalf("README MFA enrollment command = %d %s, want 200", enroll.Code, enroll.Body.String())
	}
	var enrollment dataBody[struct {
		Secret string `json:"secret"`
	}]
	if err := json.Unmarshal(enroll.Body.Bytes(), &enrollment); err != nil || enrollment.Data.Secret == "" {
		t.Fatalf("enroll body = %s", enroll.Body.String())
	}
	secret := enrollment.Data.Secret

	// now.Add(-30*time.Second) and now are always exactly one TOTP step
	// apart (totpPeriod, auth/mfa.go), one step within the server's skew of
	// now: unlike time.Now() calls at two different instants, this can't
	// land two steps apart and make the second login's code too old.
	now := time.Now()
	confirmBody := withCode(mfa[1], "<code from the app>", secret, now.Add(-30*time.Second))
	confirm := bearerPost(app, "/api/v1/auth/mfa/totp/confirm", access, confirmBody)
	if confirm.Code != http.StatusOK {
		t.Fatalf("README MFA confirm command = %d %s, want 200", confirm.Code, confirm.Body.String())
	}

	login1 := postJSON(t, app, "/api/v1/auth/login", mfa[2])
	if login1.Code != http.StatusUnprocessableEntity || !strings.Contains(login1.Body.String(), "mfa_code") {
		t.Fatalf("README MFA login command (without a code) = %d %s, want a 422 naming mfa_code", login1.Code, login1.Body.String())
	}

	// A code accepted at confirm can't be reused: the second login needs a
	// fresh one, the next TOTP step.
	login2Body := withCode(mfa[3], "<a new code from the app>", secret, now)
	login2 := postJSON(t, app, "/api/v1/auth/login", login2Body)
	if login2.Code != http.StatusOK {
		t.Fatalf("README MFA login command (with a code) = %d %s, want 200", login2.Code, login2.Body.String())
	}
}
