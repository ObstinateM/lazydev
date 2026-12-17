package api

import (
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// AwaitQuery asks to wait until services are ready. It travels in the URL of a
// GET request, and the answer is an ActionResult.
//
// The answer comes as soon as all of them are ready, or one of them cannot be any
// more, or the time is over. A task must have succeeded, and a seed must be done.
// The services go on whatever the answer is.
type AwaitQuery struct {
	// Services are names. Without any, they are those that the workspace has
	// started.
	Services []string
	Wait     time.Duration
}

// Values is the form of the query in a URL.
func (q AwaitQuery) Values() url.Values {
	return url.Values{"service": q.Services, "wait_ms": {strconv.FormatInt(q.Wait.Milliseconds(), 10)}}
}

// ParseAwaitQuery reads what Values wrote.
func ParseAwaitQuery(values url.Values) (AwaitQuery, error) {
	wait, err := strconv.ParseInt(values.Get("wait_ms"), 10, 64)
	if err != nil || wait < 0 || wait > int64(24*time.Hour/time.Millisecond) {
		return AwaitQuery{}, &Error{Code: CodeBadRequest, Message: fmt.Sprintf("invalid wait_ms %q", values.Get("wait_ms"))}
	}
	return AwaitQuery{Services: values["service"], Wait: time.Duration(wait) * time.Millisecond}, nil
}
