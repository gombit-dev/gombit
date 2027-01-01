package auth

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/gombit-dev/gombit/contract"
	"github.com/danielgtaylor/huma/v2"
)

type credentialsBody struct {
	Email    string `json:"email" minLength:"1" maxLength:"255" format:"email" example:"ada@example.com" doc:"Account email"`
	Password string `json:"password" minLength:"8" maxLength:"72" example:"correct-horse" doc:"Account password"`
}

type loginBody struct {
	Email    string `json:"email" minLength:"1" maxLength:"255" format:"email" example:"ada@example.com" doc:"Account email"`
	Password string `json:"password" minLength:"1" maxLength:"72" example:"correct-horse" doc:"Account password"`
	MFACode  string `json:"mfa_code,omitempty" maxLength:"32" example:"123456" doc:"For an account with multi-factor authentication: a code from its authenticator, or one of its recovery codes. Without it, such an account's login is a 422 on mfa_code."`
}

type refreshBody struct {
	RefreshToken string `json:"refresh_token" minLength:"1" example:"aa11..." doc:"Current refresh token"`
}

type registerInput struct {
	Body credentialsBody
}

type registerOutput struct {
	Body contract.Data[PublicUser]
}

type loginInput struct {
	Body loginBody
}

type tokenOutput struct {
	Body contract.Data[TokenPair]
}

type refreshInput struct {
	Body refreshBody
}

type logoutInput struct {
	Body refreshBody
}

type logoutResult struct {
	OK bool `json:"ok" example:"true" doc:"True when the refresh token was revoked or already invalid"`
}

type logoutOutput struct {
	Body contract.Data[logoutResult]
}

type meOutput struct {
	Body contract.Data[PublicUser]
}

func (s *Service) register(ctx context.Context, input *registerInput) (*registerOutput, error) {
	user, err := s.Register(ctx, input.Body.Email, input.Body.Password)
	if err != nil {
		return nil, mapServiceError(ctx, err)
	}
	return &registerOutput{Body: contract.Data[PublicUser]{Data: toPublicUser(user)}}, nil
}

func (s *Service) login(ctx context.Context, input *loginInput) (*tokenOutput, error) {
	_, pair, err := s.LoginMFA(ctx, input.Body.Email, input.Body.Password, input.Body.MFACode)
	if loginClientError(err) {
		return nil, mapServiceError(ctx, err)
	}
	if err != nil {
		return nil, contract.WithContext(ctx, contract.Internal("auth request failed"))
	}
	return &tokenOutput{Body: contract.Data[TokenPair]{Data: pair}}, nil
}

func (s *Service) refresh(ctx context.Context, input *refreshInput) (*tokenOutput, error) {
	pair, err := s.RotateRefresh(ctx, input.Body.RefreshToken)
	if err != nil {
		return nil, mapServiceError(ctx, err)
	}
	return &tokenOutput{Body: contract.Data[TokenPair]{Data: pair}}, nil
}

func (s *Service) logout(ctx context.Context, input *logoutInput) (*logoutOutput, error) {
	if err := s.RevokeRefresh(ctx, input.Body.RefreshToken); err != nil {
		return nil, mapServiceError(ctx, err)
	}
	return &logoutOutput{Body: contract.Data[logoutResult]{Data: logoutResult{OK: true}}}, nil
}

func (s *Service) me(ctx context.Context, _ *struct{}) (*meOutput, error) {
	user, ok := UserFromContext(ctx)
	if !ok {
		return nil, contract.WithContext(ctx, contract.Authentication("missing bearer token"))
	}
	return &meOutput{Body: contract.Data[PublicUser]{Data: toPublicUser(user)}}, nil
}

// RequireBearer is the exported Bearer gate for an application's own
// operations: it authenticates the Authorization header's access JWT and
// stores the User on the request context for UserFromContext (and
// RequireVerifiedEmail).
func (s *Service) RequireBearer() func(ctx huma.Context, next func(huma.Context)) {
	return s.requireBearer()
}

func (s *Service) requireBearer() func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		header := ctx.Header("Authorization")
		raw, ok := bearerToken(header)
		if !ok {
			writeAuthError(ctx, contract.WithContext(ctx.Context(), contract.Authentication("missing bearer token")))
			return
		}
		user, refreshID, err := s.parseAccess(ctx.Context(), raw)
		if err != nil {
			if !errors.Is(err, errInvalidAccessToken) {
				writeAuthChallenge(ctx, contract.WithContext(ctx.Context(), contract.Internal("auth request failed")), "")
				return
			}
			writeAuthError(ctx, contract.WithContext(ctx.Context(), contract.Authentication("invalid access token")))
			return
		}
		next(withSession(ctx, user, refreshID, true))
	}
}

// withSession stores the authenticated user and the refresh token row id of
// the request's session. With bearer, every 401 of the route has the Bearer
// challenge, also one that its handler returns.
//
// The values are set through Huma: its adapter also puts them on the native
// request, where Gin middleware reads the user (UserFromContext).
func withSession(ctx huma.Context, user User, refreshID uint, bearer bool) huma.Context {
	ctx = huma.WithValue(huma.WithValue(ctx, userContextKey{}, user), sessionContextKey{}, refreshID)
	if !bearer {
		return ctx
	}
	return &challengeCtx{humaContext: ctx, challenge: true}
}

// humaContext names the embedded field, whose own name would hide the method
// Context.
type humaContext huma.Context

// challengeCtx is the context of a request that passed the Bearer gate.
type challengeCtx struct {
	humaContext
	challenge bool // a 401 still needs the challenge
}

// WithContext lets the adapter see the values that later middleware sets too
// (huma.WithContext).
func (c *challengeCtx) WithContext(ctx context.Context) huma.Context {
	return &challengeCtx{humaContext: huma.WithContext(c.humaContext, ctx), challenge: c.challenge}
}

// Unwrap returns the context below, for an adapter's Unwrap (humagin.Unwrap).
func (c *challengeCtx) Unwrap() huma.Context { return c.humaContext }

func (c *challengeCtx) SetHeader(name, value string) {
	c.sent(name)
	c.humaContext.SetHeader(name, value)
}

func (c *challengeCtx) AppendHeader(name, value string) {
	c.sent(name)
	c.humaContext.AppendHeader(name, value)
}

// sent leaves the challenge to a handler that sends its own.
func (c *challengeCtx) sent(header string) {
	if strings.EqualFold(header, "WWW-Authenticate") {
		c.challenge = false
	}
}

func (c *challengeCtx) SetStatus(code int) {
	if c.challenge && code == http.StatusUnauthorized {
		c.SetHeader("WWW-Authenticate", bearerChallenge)
	}
	c.humaContext.SetStatus(code)
}

// bearerToken returns the credentials of an Authorization header in the
// Bearer scheme. The scheme is case-insensitive (RFC 9110 §11.1): clients,
// proxies and gateways send `bearer` too (#464).
func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}
	return token, true
}

// bearerChallenge is the WWW-Authenticate header of a 401 in Bearer mode.
const bearerChallenge = `Bearer realm="api"` // #nosec G101 -- a challenge, not a credential

func writeAuthError(ctx huma.Context, env *contract.ErrorEnvelope) {
	writeAuthChallenge(ctx, env, bearerChallenge)
}

// writeCookieAuthError is the cookie-mode counterpart: RFC 7235 says a 401
// challenge must name the scheme the resource uses. Cookie apps register
// cookieAuth (apiKey in gombit_access), not HTTP Bearer.
func writeCookieAuthError(ctx huma.Context, env *contract.ErrorEnvelope) {
	writeAuthChallenge(ctx, env, "")
}

func writeAuthChallenge(ctx huma.Context, env *contract.ErrorEnvelope, challenge string) {
	if env == nil {
		return
	}
	ctx.SetHeader("Content-Type", "application/json")
	if challenge != "" {
		ctx.SetHeader("WWW-Authenticate", challenge)
	}
	ctx.SetStatus(env.GetStatus())
	_ = json.NewEncoder(ctx.BodyWriter()).Encode(env)
}

// declareRetryAfter documents, on the POST operation at path, the error
// response status (declared in the operation's Errors) with the integer
// Retry-After header the runtime response sends. Declaring a specific Huma
// error suppresses the automatic default error response, so it puts the
// catch-all back.
func declareRetryAfter(api huma.API, path string, status int, description string) {
	responses := api.OpenAPI().Paths[path].Post.Responses
	declared := responses[strconv.Itoa(status)]
	minimum := 1.0
	declared.Headers = map[string]*huma.Param{
		"Retry-After": {
			Description: description,
			Required:    true,
			Schema: &huma.Schema{
				Type:    "integer",
				Minimum: &minimum,
			},
		},
	}
	responses["default"] = &huma.Response{
		Description: "Error",
		Content:     declared.Content,
	}
}

// loginClientError reports whether a login's err is the client's, answered
// as mapServiceError says, rather than a server failure.
func loginClientError(err error) bool {
	for _, target := range []error{errInvalidCredentials, ErrTooManyAttempts, errAccountDisabled, errMFARequired, errInvalidMFACode} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// invalidField is the D10 validation error for one field's one message.
func invalidField(ctx context.Context, field, msg string) error {
	return contract.WithContext(ctx, contract.Validation("The request contains invalid fields.", map[string][]string{field: {msg}}))
}

func mapServiceError(ctx context.Context, err error) error {
	var tooSoon resendTooSoonError
	var throttled *ThrottleError
	var busy backgroundBusyError
	var policy PasswordPolicyError
	switch {
	case errors.Is(err, errInvalidCredentials):
		return contract.WithContext(ctx, contract.Authentication("invalid email or password"))
	case errors.Is(err, errMFARequired):
		return invalidField(ctx, "mfa_code", "a multi-factor code is required")
	case errors.Is(err, errInvalidMFACode):
		return invalidField(ctx, "mfa_code", "invalid multi-factor code")
	case errors.Is(err, errMFAAlreadyEnabled):
		return contract.WithContext(ctx, contract.Conflict("multi-factor authentication is already enabled"))
	case errors.Is(err, errMFANotEnabled):
		return contract.WithContext(ctx, contract.Conflict("multi-factor authentication is not enabled"))
	case errors.Is(err, errNoPendingEnrollment):
		return contract.WithContext(ctx, contract.Conflict("no multi-factor enrollment is in progress"))
	case errors.Is(err, errAccountDisabled):
		return contract.WithContext(ctx, contract.Authorization("account is disabled"))
	case errors.Is(err, errInvalidRefreshToken), errors.Is(err, errRefreshReuse):
		return contract.WithContext(ctx, contract.Authentication("invalid refresh token"))
	case errors.Is(err, errInvalidAccessToken):
		return contract.WithContext(ctx, contract.Authentication("invalid access token"))
	case errors.Is(err, errEmailTaken):
		return contract.WithContext(ctx, contract.Conflict("email already registered"))
	case errors.Is(err, errInvalidEmail):
		return invalidField(ctx, "email", "must be an email address")
	case errors.As(err, &policy):
		return invalidField(ctx, policy.Field, policy.Err.Error())
	case errors.Is(err, errPasswordTooLong), errors.Is(err, errPasswordRequired):
		return invalidField(ctx, "password", err.Error())
	case errors.Is(err, errSessionEnded):
		return contract.WithContext(ctx, contract.Authentication("session has ended"))
	case errors.Is(err, errWrongCurrentPassword):
		return invalidField(ctx, "current_password", "incorrect password")
	case errors.Is(err, errPasswordChanged):
		return contract.WithContext(ctx, contract.Conflict("the password changed meanwhile; try again with the current one"))
	case errors.Is(err, errSessionNotFound):
		return contract.WithContext(ctx, contract.NotFound("session not found"))
	case errors.Is(err, errUserNotFound):
		return contract.WithContext(ctx, contract.Authentication("invalid access token"))
	case errors.Is(err, errInvalidOneTimeToken):
		return invalidField(ctx, "token", "invalid or expired token")
	case errors.Is(err, errAlreadyVerified):
		return contract.WithContext(ctx, contract.Conflict("email address is already verified"))
	case errors.As(err, &throttled):
		return huma.ErrorWithHeaders(contract.WithContext(ctx, contract.RateLimited("too many attempts; try again later")),
			http.Header{"Retry-After": []string{strconv.Itoa(throttleRetryAfterSeconds(throttled))}})
	case errors.As(err, &tooSoon):
		secs := int(math.Ceil(tooSoon.retryAfter.Seconds()))
		return huma.ErrorWithHeaders(contract.WithContext(ctx, contract.RateLimited("a verification message was sent less than a minute ago")),
			http.Header{"Retry-After": []string{strconv.Itoa(max(secs, 1))}})
	case errors.As(err, &busy):
		secs := int(math.Ceil(busy.retryAfter.Seconds()))
		return huma.ErrorWithHeaders(contract.WithContext(ctx, contract.DependencyUnavailable("the server is busy; try again shortly")),
			http.Header{"Retry-After": []string{strconv.Itoa(max(secs, 1))}})
	case errors.Is(err, ErrNoMailer):
		return contract.WithContext(ctx, contract.DependencyUnavailable("email delivery is not configured"))
	case errors.Is(err, errMailNotSent):
		return contract.WithContext(ctx, contract.DependencyUnavailable("the message could not be sent; try again"))
	default:
		return contract.WithContext(ctx, contract.Internal("auth request failed"))
	}
}

type userContextKey struct{}

// UserFromContext returns the authenticated user stored by requireBearer or
// RequireCookieSession.
func UserFromContext(ctx context.Context) (User, bool) {
	if ctx == nil {
		return User{}, false
	}
	user, ok := ctx.Value(userContextKey{}).(User)
	return user, ok
}

type sessionContextKey struct{}

// sessionFromContext returns the refresh token row id of the request's
// session, stored alongside the user by requireBearer or
// RequireCookieSession.
func sessionFromContext(ctx context.Context) (uint, bool) {
	id, ok := ctx.Value(sessionContextKey{}).(uint)
	return id, ok && id != 0
}
