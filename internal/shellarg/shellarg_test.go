package shellarg

import (
	"os/exec"
	"testing"
)

func TestQuote(t *testing.T) {
	sh, shErr := exec.LookPath("sh")
	for in, want := range map[string]string{
		"db/migrations":        "db/migrations",
		"../db-2/m_1.v2":       "../db-2/m_1.v2",
		"C:/app/migrações":     "C:/app/migrações",
		"":                     `""`,
		"db migs":              `"db migs"`,
		"~/migs":               `"~/migs"`,
		"it's (mine); & *":     `"it's (mine); & *"`,
		"a$HOME":               `'a$HOME'`,
		"a`id`":                "'a`id`'",
		`back\slash "q" it's!`: `'back\slash "q" it'\''s!'`,
		"two\nlines":           "\"two\nlines\"",
	} {
		got := Quote(in)
		if got != want {
			t.Errorf("Quote(%q) = %s, want %s", in, got, want)
		}
		if shErr != nil {
			continue
		}
		out, err := exec.Command(sh, "-c", "printf '%s|' "+got).Output() // #nosec G204 -- what the test is about
		if err != nil || string(out) != in+"|" {
			t.Errorf("sh reads %s as %q (%v), want %q", got, out, err, in)
		}
	}
}
