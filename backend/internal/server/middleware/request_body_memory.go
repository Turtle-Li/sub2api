package middleware

import (
	"errors"
	"net/http"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/gin-gonic/gin"
)

// RejectRequestBodyReadError handles early ingress termination before the route
// handler runs. Cancelled clients have no response body and an uncommitted
// response is marked 499, matching the gateway handler's cancellation path.
// A read deadline on HTTP/1 also cancels the request context; timeouts are left
// to AbortWithRequestBodyReadFailure (408).
func RejectRequestBodyReadError(c *gin.Context, component string, err error) bool {
	if err != nil && c != nil && c.Request != nil && c.Request.Context().Err() != nil && !pkghttputil.IsRequestBodyReadTimeout(err) {
		logRequestBodyReadFailure(c, component, pkghttputil.DescribeRequestBodyReadFailure(c.Request, err))
		if !c.Writer.Written() {
			c.Status(499)
		}
		c.Abort()
		return true
	}
	return RejectRequestBodyMemoryOverload(c, err)
}

// RejectRequestBodyMemoryOverload keeps temporary capacity errors distinct
// from invalid JSON and the per-request 413 size limit.
func RejectRequestBodyMemoryOverload(c *gin.Context, err error) bool {
	if errors.Is(err, pkghttputil.ErrLargeRequestBodyBusy) {
		rejectLargeRequestBodyBusy(c)
		return true
	}
	if !errors.Is(err, pkghttputil.ErrRequestBodyMemoryBudget) {
		return false
	}
	c.Header("Retry-After", "1")
	groupModelAllowlistErrorWriter(c)(c, http.StatusServiceUnavailable, "Request body buffering capacity is exhausted; retry later")
	c.Abort()
	return true
}

func rejectLargeRequestBodyBusy(c *gin.Context) {
	MarkIngressRejected(c, IngressRejectLargeRequestBodyBusy)
	// Large requests can hold the slot for a stream or an asynchronous task.
	// A one-second retry just encourages SDKs to resend megabytes immediately.
	c.Header("Retry-After", "10")
	if c.Request.ProtoMajor == 1 {
		// Do not drain an unfinished upload before returning the response.
		// This applies only to the rejected HTTP/1 request, not to other streams.
		c.Header("Connection", "close")
	}
	const message = "Large request body capacity is busy; retry later"
	const status = http.StatusServiceUnavailable
	path := c.FullPath()
	if path == "" {
		path = c.Request.URL.Path
	}
	_, protocol := ingressRejectRoute(path)
	switch protocol {
	case "google":
		c.JSON(status, gin.H{"error": gin.H{"code": status, "status": "UNAVAILABLE", "message": message}})
	case "anthropic":
		c.JSON(status, gin.H{"type": "error", "error": gin.H{"type": "overloaded_error", "message": message}})
	default:
		c.JSON(status, gin.H{"error": gin.H{"type": "server_error", "code": "large_request_body_busy", "message": message}})
	}
	c.Abort()
}
