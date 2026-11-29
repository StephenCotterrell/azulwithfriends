package turnpush

import (
	"context"
	"net/http"
)

// Run pending delivery synchronously against a test receiver. Production code
// has neither an endpoint override nor a route to trigger the worker.
func DrainForTest(ctx context.Context, s *Service, client *http.Client) {
	s.options.HTTPClient = client
	for len(s.queue) > 0 {
		s.deliver(ctx, <-s.queue)
	}
}
