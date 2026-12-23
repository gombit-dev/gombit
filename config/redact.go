package config

import "strings"

// RedactedSecret is the placeholder used in place of passwords and DSN userinfo.
const RedactedSecret = "*****"

// Redacted returns a copy of c with secret-bearing fields replaced so it is
// safe to print (DSN userinfo/passwords and Redis password).
func (c Config) Redacted() Config {
	out := c
	out.Database.DSN = RedactDSN(c.Database.DSN)
	if strings.TrimSpace(c.Cache.Redis.Password) != "" {
		out.Cache.Redis.Password = RedactedSecret
	}
	if strings.TrimSpace(c.Auth.JWTSecret) != "" {
		out.Auth.JWTSecret = RedactedSecret
	}
	if strings.TrimSpace(c.Storage.URLSecret) != "" {
		out.Storage.URLSecret = RedactedSecret
	}
	if strings.TrimSpace(c.Storage.S3.SecretAccessKey) != "" {
		out.Storage.S3.SecretAccessKey = RedactedSecret
	}
	return out
}

// RedactDSN returns dsn with every password replaced: the one of the user in a
// URL or a MySQL DSN, and the value of any key that ends in password, pwd or
// pass, in a libpq key=value DSN or in the parameters of the others. A DSN
// without one is unchanged.
func RedactDSN(dsn string) string {
	trimmed := strings.TrimSpace(dsn)
	if trimmed == "" {
		return dsn
	}
	var b strings.Builder
	end := 0
	for _, s := range findDSNSecrets(trimmed).spans {
		b.WriteString(trimmed[end:s.start])
		b.WriteString(RedactedSecret)
		end = s.end
	}
	b.WriteString(trimmed[end:])
	return b.String()
}

// SanitizeError returns err.Error() with known secrets from cfg removed.
func SanitizeError(err error, cfg Config) string {
	if err == nil {
		return ""
	}
	return SanitizeSecretText(err.Error(), cfg)
}

// SanitizeSecretText replaces known secrets from cfg inside text.
func SanitizeSecretText(text string, cfg Config) string {
	if text == "" {
		return text
	}
	if dsn := strings.TrimSpace(cfg.Database.DSN); dsn != "" {
		text = sanitizeDSNText(text, dsn)
	}
	if password := cfg.Cache.Redis.Password; password != "" {
		text = strings.ReplaceAll(text, password, RedactedSecret)
	}
	for _, secret := range []string{cfg.Auth.JWTSecret, cfg.Storage.URLSecret, cfg.Storage.S3.SecretAccessKey} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, RedactedSecret)
		}
	}
	return text
}
