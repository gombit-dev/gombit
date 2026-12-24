package framework

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/contract"
)

// abortNotFound answers a request for which no route exists with the D10 404
// envelope (issue #438), as enableMethodNotAllowed does for 405. Gin's default
// 404 is a text/plain "404 page not found", which an API client parsing the
// error body as JSON (the generated TypeScript client's unwrap) cannot read, and
// which carries no request_id to correlate the failure with.
func abortNotFound(c *gin.Context) {
	env := contract.WithContext(c.Request.Context(), contract.NotFound(http.StatusText(http.StatusNotFound)))
	c.AbortWithStatusJSON(env.GetStatus(), env)
}

// recoverWithEnvelope is the runtime stack's panic recovery. It is
// gin.CustomRecovery, so it logs the panic and its stack and handles a broken
// client connection exactly as gin.Recovery does, but it answers a recovered
// panic with the D10 500 envelope instead of an empty body with no
// Content-Type (issue #438). When the handler had already started its response
// before panicking, it only aborts: anything written now would be appended to
// that partial response.
//
// A panic with http.ErrAbortHandler is not an error to answer but the handler
// asking net/http to cut the connection, so that the client does not take the
// response for a complete one (issue #692). gin.CustomRecovery would log it and
// end the response normally, so catchAbort, the next layer, keeps it from
// getting there, and it goes on from here.
func recoverWithEnvelope() gin.HandlerFunc {
	recovery := gin.CustomRecovery(func(c *gin.Context, _ any) {
		if c.Writer.Written() {
			c.Abort()
			return
		}
		env := contract.WithContext(c.Request.Context(), contract.Internal(http.StatusText(http.StatusInternalServerError)))
		c.AbortWithStatusJSON(env.GetStatus(), env)
	})
	return func(c *gin.Context) {
		recovery(c)
		if rec, ok := c.Get(abortPanicKey{}); ok {
			panic(rec)
		}
	}
}

// abortPanicKey is the context key of the http.ErrAbortHandler panic that
// catchAbort hands to recoverWithEnvelope.
type abortPanicKey struct{}

// catchAbort must be the layer right after recoverWithEnvelope, which see. Any
// other panic continues, with its stack.
func catchAbort(c *gin.Context) {
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
			c.Set(abortPanicKey{}, rec)
			c.Abort()
			return
		}
		panic(rec)
	}()
	c.Next()
}
