package graphql

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
)

type Op struct {
	Type      string          `json:"type"` // query | mutation | subscription
	Name      string          `json:"name"`
	Query     string          `json:"query,omitempty"`
	Variables json.RawMessage `json:"variables,omitempty"`
	Persisted bool            `json:"persisted,omitempty"` // Automatic Persisted Query (hash only, no text)
}

type Brief struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type gqlReq struct {
	Query         string          `json:"query"`
	OperationName string          `json:"operationName"`
	Variables     json.RawMessage `json:"variables"`
	Extensions    json.RawMessage `json:"extensions"`
}

var (
	gqlComment = regexp.MustCompile(`#[^\n]*`)
	gqlOpRe    = regexp.MustCompile(`\b(query|mutation|subscription)\b\s*([_A-Za-z][_0-9A-Za-z]*)?`)
)

// Parse detects GraphQL requests: POST with JSON (one operation or a batch) or GET with ?query= / ?extensions=.
func Parse(method string, u *url.URL, contentType string, body []byte) []Op {
	pathLooksGQL := strings.Contains(strings.ToLower(u.Path), "graphql")

	if method == "GET" {
		q := u.Query()
		r := gqlReq{
			Query:         q.Get("query"),
			OperationName: q.Get("operationName"),
			Variables:     rawOrNil(q.Get("variables")),
			Extensions:    rawOrNil(q.Get("extensions")),
		}
		if op, ok := toOp(r, pathLooksGQL); ok {
			return []Op{op}
		}
		return nil
	}

	b := bytes.TrimSpace(body)
	if len(b) == 0 || !strings.Contains(strings.ToLower(contentType), "json") && !pathLooksGQL {
		return nil
	}
	var reqs []gqlReq
	switch b[0] {
	case '{':
		var r gqlReq
		if json.Unmarshal(b, &r) != nil {
			return nil
		}
		reqs = []gqlReq{r}
	case '[':
		if json.Unmarshal(b, &reqs) != nil {
			return nil
		}
	default:
		return nil
	}
	var ops []Op
	for _, r := range reqs {
		if op, ok := toOp(r, pathLooksGQL); ok {
			ops = append(ops, op)
		}
	}
	return ops
}

func toOp(r gqlReq, pathLooksGQL bool) (Op, bool) {
	persisted := bytes.Contains(r.Extensions, []byte("persistedQuery"))
	if r.Query == "" && !persisted && !(r.OperationName != "" && pathLooksGQL) {
		return Op{}, false
	}
	op := Op{Type: "query", Name: r.OperationName, Query: r.Query, Persisted: persisted && r.Query == ""}
	if len(r.Variables) > 0 && string(r.Variables) != "null" {
		op.Variables = r.Variables
	}
	if r.Query != "" {
		clean := gqlComment.ReplaceAllString(r.Query, "")
		if m := gqlOpRe.FindStringSubmatch(clean); m != nil {
			op.Type = m[1]
			if op.Name == "" {
				op.Name = m[2]
			}
		} else if !strings.HasPrefix(strings.TrimSpace(clean), "{") {
			return Op{}, false
		}
	}
	return op, true
}

func rawOrNil(s string) json.RawMessage {
	if s == "" || !json.Valid([]byte(s)) {
		return nil
	}
	return json.RawMessage(s)
}

func HasErrors(body []byte) bool {
	b := bytes.TrimSpace(body)
	if len(b) == 0 {
		return false
	}
	type resp struct {
		Errors json.RawMessage `json:"errors"`
	}
	nonEmpty := func(r json.RawMessage) bool {
		s := strings.TrimSpace(string(r))
		return s != "" && s != "null" && s != "[]"
	}
	if b[0] == '[' {
		var rs []resp
		if json.Unmarshal(b, &rs) == nil {
			for _, r := range rs {
				if nonEmpty(r.Errors) {
					return true
				}
			}
		}
		return false
	}
	var r resp
	return json.Unmarshal(b, &r) == nil && nonEmpty(r.Errors)
}
