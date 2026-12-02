package retrieve

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp"
)

// Error codes for the frontend.
const (
	CodeAuth     = "auth"
	CodeTooMany  = "too_many"
	CodeTimeout  = "timeout"
	CodeConnect  = "connect"
	CodeServer   = "server"
	CodeNoServer = "no_server"
	CodeInternal = "internal"
	CodeNoGroup  = "no_group"
)

func errorCode(err error) string {
	var ne *nntp.Error
	var nerr net.Error
	var oe *net.OpError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errNoServer):
		return CodeNoServer
	case errors.Is(err, nntp.ErrAuth):
		return CodeAuth
	case errors.Is(err, nntp.ErrTooMany):
		return CodeTooMany
	case errors.As(err, &ne) && (ne.Code == 411):
		return CodeNoGroup
	case errors.As(err, &ne):
		return CodeServer
	case errors.As(err, &nerr) && nerr.Timeout():
		return CodeTimeout
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET), errors.As(err, &oe), errors.Is(err, nntp.ErrServerClose),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
		return CodeConnect
	case errors.Is(err, context.DeadlineExceeded):
		return CodeTimeout
	}
	return CodeInternal
}

// transient reports whether retrying may help.
func transient(err error) bool {
	switch errorCode(err) {
	case CodeTooMany, CodeTimeout, CodeConnect:
		return true
	case CodeServer:
		var ne *nntp.Error
		// 4xx except "no such group/article" are temporary on most servers.
		return errors.As(err, &ne) && ne.Code >= 400 && ne.Code < 500 && ne.Code != 411 && ne.Code != 423 && ne.Code != 430
	}
	return false
}

var errNoServer = errors.New("no news server configured")

// retryPolicy decides how often an operation is retried.
type retryPolicy struct {
	attempts int
	base     time.Duration
}

var defaultRetry = retryPolicy{attempts: 5, base: 2 * time.Second}

// withRetry runs fn, retrying transient errors with exponential back-off.
// A "too many connections" answer lowers the pool's limit first.
func withRetry(ctx context.Context, pool *nntp.Pool, rp retryPolicy, fn func() error) error {
	var err error
	delay := rp.base
	for attempt := 1; attempt <= rp.attempts; attempt++ {
		err = fn()
		if err == nil || !transient(err) || ctx.Err() != nil {
			return err
		}
		if errors.Is(err, nntp.ErrTooMany) && pool != nil && pool.Max() > 1 {
			pool.SetMax(pool.Max() - 1)
		}
		if attempt == rp.attempts {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
		delay *= 2
		if delay > time.Minute {
			delay = time.Minute
		}
	}
	return err
}
