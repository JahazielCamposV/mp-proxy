package capture

import (
	"net/http"
	"net/url"
	"sort"
	"time"
)

type harNV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func harHeaders(h http.Header) []harNV {
	out := []harNV{}
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, v := range h[k] {
			out = append(out, harNV{k, v})
		}
	}
	return out
}

// BuildHAR renders entries as a HAR 1.2 document.
func BuildHAR(entries []Entry) map[string]any {
	list := []map[string]any{}
	for _, e := range entries {
		qs := []harNV{}
		if u, err := url.Parse(e.URL); err == nil {
			for k, vv := range u.Query() {
				for _, v := range vv {
					qs = append(qs, harNV{k, v})
				}
			}
		}
		req := map[string]any{
			"method": e.Method, "url": e.URL, "httpVersion": "HTTP/1.1",
			"headers": harHeaders(e.ReqHeaders), "queryString": qs, "cookies": []any{},
			"headersSize": -1, "bodySize": e.ReqSize,
		}
		if e.ReqSize > 0 {
			req["postData"] = map[string]any{"mimeType": e.ReqHeaders.Get("Content-Type"), "text": e.ReqBody}
		}
		mime := e.ContentType
		if mime == "" {
			mime = "x-unknown"
		}
		list = append(list, map[string]any{
			"startedDateTime": e.Start.Format(time.RFC3339Nano),
			"time":            e.DurationMs,
			"request":         req,
			"response": map[string]any{
				"status": e.Status, "statusText": e.StatusText, "httpVersion": "HTTP/1.1",
				"headers": harHeaders(e.RespHeaders), "cookies": []any{},
				"content":     map[string]any{"size": e.RespSize, "mimeType": mime, "text": e.RespBody},
				"redirectURL": e.RespHeaders.Get("Location"), "headersSize": -1, "bodySize": e.RespSize,
			},
			"cache":   map[string]any{},
			"timings": map[string]any{"send": 0, "wait": e.DurationMs, "receive": 0},
		})
	}
	return map[string]any{"log": map[string]any{
		"version": "1.2",
		"creator": map[string]any{"name": "mapproxy", "version": "0.2"},
		"entries": list,
	}}
}
