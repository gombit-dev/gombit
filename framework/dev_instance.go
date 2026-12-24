package framework

import (
	"os"

	"github.com/gin-gonic/gin"

	"github.com/gombit-dev/gombit/internal/devinstance"
)

// useDevInstance makes the app name the `gombit dev` that started it, in a
// header of its OpenAPI document. An app started any other way has no id and
// gets no middleware.
func useDevInstance(router *gin.Engine) {
	id := os.Getenv(devinstance.Env)
	if id == "" {
		return
	}
	router.Use(func(c *gin.Context) {
		if c.Request.URL.Path == devinstance.SpecPath {
			c.Header(devinstance.Header, id)
		}
		c.Next()
	})
}
