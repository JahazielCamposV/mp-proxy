package proxy

import (
	"context"
	"net/http"
)

type replayKey struct{}

type replayOpts struct {
	of    int64 // original id (-1 = new request)
	noMap bool
}

// Replay runs a request built by the inspector through the same path as the browser traffic, so it is
// captured as one more row. of is the id of the replayed entry (-1 for a new request); applyRules
// decides whether the mapping rules apply. It returns the id of the created row and the status.
func (p *Proxy) Replay(req *http.Request, of int64, applyRules bool) (id int64, status int) {
	ctx := context.WithValue(req.Context(), replayKey{}, replayOpts{of: of, noMap: !applyRules})
	res := p.forward(&discardResponseWriter{}, req.WithContext(ctx), true, true)
	return res.ID, res.Status
}

// discardResponseWriter drops the replayed response: the inspector row already keeps what is needed.
type discardResponseWriter struct{ h http.Header }

func (d *discardResponseWriter) Header() http.Header {
	if d.h == nil {
		d.h = http.Header{}
	}
	return d.h
}
func (d *discardResponseWriter) Write(b []byte) (int, error) { return len(b), nil }
func (d *discardResponseWriter) WriteHeader(int)             {}
