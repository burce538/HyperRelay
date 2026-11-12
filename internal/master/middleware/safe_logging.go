package middleware

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"net/http"
	"runtime/debug"
)

// Access logs deliberately exclude query strings, headers, bodies and panic
// values: legacy clients may still carry credentials in their request URL.
func SafeAccessLog(writer io.Writer) gin.HandlerFunc {
	if writer == nil {
		writer = gin.DefaultWriter
	}
	return func(c *gin.Context) {
		path := c.Request.URL.EscapedPath()
		c.Next()
		fmt.Fprintf(writer, "[HTTP] status=%d method=%s path=%s\n", c.Writer.Status(), c.Request.Method, path)
	}
}
func SafeRecovery(writer io.Writer) gin.HandlerFunc {
	if writer == nil {
		writer = gin.DefaultErrorWriter
	}
	return func(c *gin.Context) {
		defer func() {
			if recover() != nil {
				fmt.Fprintf(writer, "[HTTP] handler panic\n%s", debug.Stack())
				if !c.Writer.Written() {
					c.AbortWithStatus(http.StatusInternalServerError)
				} else {
					c.Abort()
				}
			}
		}()
		c.Next()
	}
}
