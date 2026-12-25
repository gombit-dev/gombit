package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// secretSettings are the settings that hold a key an app signs or encrypts
// with. env and code find a value for one in a file: env in a .env, a shell
// command, YAML or JSON, and code in Go.
var secretSettings = []struct {
	field string
	set   func(*Config, string)
	env   *regexp.Regexp
	code  *regexp.Regexp
}{
	{"Auth.JWTSecret", func(c *Config, s string) { c.Auth.JWTSecret = s }, secretEnv(envJWTSecret), secretCode("JWTSecret")},
	{"Auth.MFAKey", func(c *Config, s string) { c.Auth.MFAKey = s }, secretEnv(envAuthMFAKey), secretCode("MFAKey")},
	{"Storage.URLSecret", func(c *Config, s string) { c.Storage.URLSecret = s }, secretEnv(envStorageURLSecret), secretCode("URLSecret")},
}

func secretEnv(name string) *regexp.Regexp {
	return regexp.MustCompile(name + `["']?[ \t]*[=:][ \t]*["']?([^\s"'` + "`" + `\\]+)`)
}

func secretCode(name string) *regexp.Regexp {
	return regexp.MustCompile(name + `[ \t]*(?:=|:=|:)[ \t]*["` + "`" + `]([^"` + "`" + `]+)["` + "`" + `]`)
}

// refusesInProduction reports whether production validation has an error for
// field when set puts secret there. The error must not repeat the secret.
func refusesInProduction(t *testing.T, field string, set func(*Config, string), secret string) bool {
	t.Helper()
	cfg := DefaultFor(EnvironmentProduction)
	set(&cfg, secret)
	err := cfg.Validate()
	if err == nil {
		return false
	}
	errs, ok := err.(FieldErrors)
	if !ok {
		t.Fatalf("Validate() error type = %T, want FieldErrors", err)
	}
	return slices.ContainsFunc(errs, func(e FieldError) bool {
		return e.Field == field && e.Value == "" && !strings.Contains(e.Message, secret)
	})
}

func TestProductionRefusesPublishedSecrets(t *testing.T) {
	for _, s := range secretSettings {
		for _, secret := range publishedSecrets {
			if !refusesInProduction(t, s.field, s.set, secret) {
				t.Errorf("production accepts %q as %s", secret, s.field)
			}
			// They stay usable in development, except where they are too short.
			cfg := Default()
			s.set(&cfg, secret)
			if err := cfg.Validate(); err != nil && len(secret) >= 32 {
				t.Errorf("development refuses %q as %s: %v", secret, s.field, err)
			}
		}
		if refusesInProduction(t, s.field, s.set, strings.Repeat("k7", 20)) {
			t.Errorf("production refuses a secret of the app's own as %s", s.field)
		}
	}
}

// TestProductionRefusesEveryPublishedSecret looks for secrets in all of the
// repository: a value that someone can copy from the docs, an example or a
// template must not work in production (issue #504). Go tests are left out, as
// their fixtures are not something to copy, and so is a local .env.
func TestProductionRefusesEveryPublishedSecret(t *testing.T) {
	found := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || d.Name() == ".env" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304 G122 -- a file of this repository.
		if err != nil {
			return err
		}
		for _, s := range secretSettings {
			for _, re := range []*regexp.Regexp{s.env, s.code} {
				for _, m := range re.FindAllSubmatch(data, -1) {
					secret := string(m[1])
					found[secret] = true
					if !refusesInProduction(t, s.field, s.set, secret) {
						t.Errorf("%s publishes %q, which production accepts as %s: add it to publishedSecrets", path, secret, s.field)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The scan is only worth something if it finds the ones that are there.
	for _, secret := range publishedSecrets {
		if !found[secret] && secret != historicalDevelopmentJWTPlaceholder {
			t.Errorf("the scan did not find %q", secret)
		}
	}
}
