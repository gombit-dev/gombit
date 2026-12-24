package framework

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
)

// headRequestKey is the context key under which headAsGet keeps the client's
// HEAD request while Gin routes it as a GET.
type headRequestKey struct{}

// headAsGet answers a HEAD request that has no HEAD route as Gin would answer a
// GET for the same path (issue #502): RFC 9110 §9.3.2 wants the status and
// headers of the GET, without a body. Gin has one route tree per method and
// does not derive HEAD from GET, so with enableMethodNotAllowed a HEAD health
// check on /livez was a 405.
//
// Only Gin can find the GET route with its group middleware (which may be what
// authorizes it), so the request goes through the router a second time as a
// GET. This handler must be the first one: the rest of the chain then runs once,
// in the second pass. There, the client's HEAD request is put back before
// anything else runs, so middleware and handlers see the method the client
// sent, as they do under http.ServeMux. net/http drops the body they write.
//
// A route registered for HEAD wins, because Gin finds it in the first pass.
func headAsGet(router *gin.Engine) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodHead:
			if c.FullPath() != "" {
				return
			}
			head := c.Request
			get := head.WithContext(context.WithValue(head.Context(), headRequestKey{}, head))
			get.Method = http.MethodGet
			c.Request = get
			// Undo what Gin set for the 404 or 405 it was about to send. If the
			// GET has no route either, the second pass sets its own.
			c.Writer.Header().Del("Allow")
			c.Status(http.StatusOK)
			router.HandleContext(c)
			c.Abort()
		case http.MethodGet:
			if head, ok := c.Request.Context().Value(headRequestKey{}).(*http.Request); ok {
				c.Request = head
			}
		}
	}
}
