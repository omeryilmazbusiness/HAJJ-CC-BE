package httpx

import "net/http"

// Routes serves mux, answering requests that match no route with problem
// documents instead of the mux's plain text. A catch-all "/" route cannot do
// this: it would also match known paths called with the wrong method and turn
// every 405 into a 404.
func (rs *Responder) Routes(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallback, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}

		// The mux's own fallback knows whether the path exists under another
		// method. Run it against a recorder to learn its verdict.
		verdict := &verdictRecorder{header: http.Header{}}
		fallback.ServeHTTP(verdict, r)

		p := newProblem(http.StatusNotFound, "route_not_found", "No such route.", nil)
		switch verdict.status {
		case http.StatusNotFound:
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", verdict.header.Get("Allow"))
			p = newProblem(http.StatusMethodNotAllowed, "method_not_allowed", "This route does not support the request method.", nil)
		default: // a redirect to the canonical path
			fallback.ServeHTTP(w, r)
			return
		}
		p.RequestID = RequestIDFrom(r.Context())
		writeProblem(w, p)
	})
}

// verdictRecorder keeps the status and headers of a response and drops its
// body.
type verdictRecorder struct {
	header http.Header
	status int
}

func (s *verdictRecorder) Header() http.Header { return s.header }

func (s *verdictRecorder) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
}

func (s *verdictRecorder) Write(b []byte) (int, error) {
	s.WriteHeader(http.StatusOK)
	return len(b), nil
}
