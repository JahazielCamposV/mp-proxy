package proxy

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/capture"
	"github.com/JahazielCamposV/mp-proxy/internal/graphql"
)

// countingReader counts bytes read; atomic because the transport reads from its own goroutine.
type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

type forwardResult struct {
	ID      int64
	Status  int
	BodyErr error // the response body could not be copied after the headers were sent: the response is cut
}

type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}

// forward forwards an already readable HTTP request. intercept: the host is in Sitios (rules apply);
// record: it is recorded in the inspector (also plain HTTP of other hosts).
// If copying the response body fails it returns BodyErr: the caller must cut the connection.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, intercept, record bool) forwardResult {
	start := time.Now()
	orig := *r.URL
	target := r.URL
	mapped := false
	opts, _ := r.Context().Value(replayKey{}).(replayOpts)

	// Only the first bodyLimit bytes are read ahead for the inspector; a bigger body is streamed on.
	var body io.Reader = r.Body
	var prefix []byte
	var streamed *countingReader
	if record && r.Body != nil && r.Body != http.NoBody {
		b, err := io.ReadAll(io.LimitReader(r.Body, int64(p.bodyLimit)+1))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return forwardResult{Status: http.StatusBadRequest}
		}
		prefix = b
		if len(b) > p.bodyLimit {
			streamed = &countingReader{r: io.MultiReader(bytes.NewReader(b), r.Body)}
			body = streamed
		} else {
			body = bytes.NewReader(b)
		}
	}
	reqTrunc := streamed != nil
	capped := prefix[:min(len(prefix), p.bodyLimit)]

	// Mapping happens after reading the body: rules can be limited to a GraphQL operation.
	var gql []graphql.Op
	if record {
		gql = graphql.Parse(r.Method, &orig, r.Header.Get("Content-Type"), capped)
	}
	if intercept && !opts.noMap {
		var ops []string
		for _, op := range gql {
			ops = append(ops, op.Name)
		}
		target, mapped = p.MapURL(r.URL, ops)
	}

	out, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return forwardResult{Status: http.StatusBadGateway}
	}
	out.Header = r.Header.Clone()
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	if record {
		// Without Accept-Encoding, Go asks for gzip and decompresses it itself: that way bodies can be read and searched.
		out.Header.Del("Accept-Encoding")
		if reqTrunc {
			out.ContentLength = r.ContentLength // may be -1: then it goes chunked
		} else {
			out.ContentLength = int64(len(prefix))
		}
	} else {
		out.ContentLength = r.ContentLength
	}
	out.Host = target.Host

	reqSize := func() int64 {
		if streamed != nil && r.ContentLength < 0 {
			return streamed.n.Load()
		}
		if reqTrunc {
			return r.ContentLength
		}
		return int64(len(prefix))
	}

	var e *capture.Entry
	if record {
		e = &capture.Entry{
			Start: start, Method: r.Method, URL: orig.String(), Host: orig.Host, Path: orig.RequestURI(),
			ReqHeaders: r.Header.Clone(), ReqSize: reqSize(), ReqTrunc: reqTrunc, ReplayOf: opts.of,
		}
		if mapped {
			e.MappedURL = target.String()
		}
		e.ReqBody, e.ReqBinary = capture.TextBody(capped, r.Header.Get("Content-Type"), reqTrunc)
		e.GQL = gql
		p.store.Add(e)
	}

	var resp *http.Response
	if target.Scheme == "file" {
		resp, err = localResponse(target.Path)
	} else {
		resp, err = p.transport.RoundTrip(out)
	}
	if err != nil {
		var id int64
		if e != nil {
			id = e.ID
			p.store.Update(e, func() {
				e.Error, e.Done, e.DurationMs, e.ReqSize = err.Error(), true, time.Since(start).Milliseconds(), reqSize()
			})
			log.Printf("✗ %s %s -> error: %v", r.Method, orig.String(), err)
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return forwardResult{ID: id, Status: http.StatusBadGateway}
	}
	defer resp.Body.Close()

	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, vv := range resp.Header {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	if e == nil {
		_, copyErr := io.Copy(flushWriter{w}, resp.Body)
		return forwardResult{Status: resp.StatusCode, BodyErr: copyErr}
	}

	p.store.Update(e, func() {
		e.Status = resp.StatusCode
		e.StatusText = http.StatusText(resp.StatusCode)
		e.RespHeaders = resp.Header.Clone()
		e.ContentType = resp.Header.Get("Content-Type")
		e.DurationMs = time.Since(start).Milliseconds()
	})

	cb := capture.NewBodyBuffer(p.bodyLimit)
	_, copyErr := io.Copy(flushWriter{w}, io.TeeReader(resp.Body, cb))

	p.store.Update(e, func() {
		e.Done = true
		e.DurationMs = time.Since(start).Milliseconds()
		e.ReqSize = reqSize()
		e.RespSize = cb.Total()
		e.RespTrunc = cb.Truncated()
		e.RespBody, e.RespBinary = capture.TextBody(cb.Bytes(), e.ContentType, e.RespTrunc)
		if len(e.GQL) > 0 {
			e.GQLErrors = graphql.HasErrors(cb.Bytes())
		}
		if copyErr != nil {
			e.Error = "respuesta cortada: " + copyErr.Error()
		}
	})

	label := orig.String()
	if len(e.GQL) > 0 {
		label += "  {" + e.GQL[0].Type + " " + e.GQL[0].Name + "}"
	}
	switch {
	case copyErr != nil:
		log.Printf("✗ %s %s  [%d] respuesta cortada: %v", r.Method, label, resp.StatusCode, copyErr)
	case mapped:
		log.Printf("→ %s %s  ⇒  %s  [%d] %dms", r.Method, label, target, resp.StatusCode, e.DurationMs)
	default:
		log.Printf("→ %s %s  [%d] %dms", r.Method, label, resp.StatusCode, e.DurationMs)
	}
	return forwardResult{ID: e.ID, Status: resp.StatusCode, BodyErr: copyErr}
}
