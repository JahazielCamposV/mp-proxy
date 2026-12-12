package capture

import (
	"net/http"
	"strings"
	"time"

	"github.com/JahazielCamposV/mp-proxy/internal/graphql"
)

type Entry struct {
	ID          int64        `json:"id"`
	Start       time.Time    `json:"start"`
	DurationMs  int64        `json:"durationMs"`
	Done        bool         `json:"done"`
	Method      string       `json:"method"`
	URL         string       `json:"url"`
	Host        string       `json:"host"`
	Path        string       `json:"path"`
	MappedURL   string       `json:"mappedUrl,omitempty"`
	Status      int          `json:"status"`
	StatusText  string       `json:"statusText,omitempty"`
	Error       string       `json:"error,omitempty"`
	ReqHeaders  http.Header  `json:"reqHeaders"`
	ReqBody     string       `json:"reqBody"`
	ReqSize     int64        `json:"reqSize"`
	ReqBinary   bool         `json:"reqBinary,omitempty"`
	ReqTrunc    bool         `json:"reqTruncated,omitempty"`
	RespHeaders http.Header  `json:"respHeaders"`
	RespBody    string       `json:"respBody"`
	RespSize    int64        `json:"respSize"`
	RespBinary  bool         `json:"respBinary,omitempty"`
	RespTrunc   bool         `json:"respTruncated,omitempty"`
	ContentType string       `json:"contentType"`
	GQL         []graphql.Op `json:"gql,omitempty"`
	GQLErrors   bool         `json:"gqlErrors,omitempty"`
	Tunnel      bool         `json:"tunnel,omitempty"`   // non-intercepted HTTPS: only host, bytes and duration
	ReplayOf    int64        `json:"replayOf,omitempty"` // >0 if replayed from the inspector (original id; -1 = new)
}

type Summary struct {
	ID        int64           `json:"id"`
	Start     int64           `json:"start"`
	Dur       int64           `json:"dur"`
	Done      bool            `json:"done"`
	Method    string          `json:"method"`
	Host      string          `json:"host"`
	Path      string          `json:"path"`
	Mapped    bool            `json:"mapped,omitempty"`
	Status    int             `json:"status"`
	Error     string          `json:"error,omitempty"`
	Size      int64           `json:"size"`
	Type      string          `json:"type"`
	GQL       []graphql.Brief `json:"gql,omitempty"`
	GQLErrors bool            `json:"gqlErrors,omitempty"`
	ReplayOf  int64           `json:"replayOf,omitempty"`
	Tunnel    bool            `json:"tunnel,omitempty"`
	Sent      int64           `json:"sent,omitempty"`
}

func (e *Entry) summary() Summary {
	s := Summary{
		ID: e.ID, Start: e.Start.UnixMilli(), Dur: e.DurationMs, Done: e.Done,
		Method: e.Method, Host: e.Host, Path: e.Path, Mapped: e.MappedURL != "",
		Status: e.Status, Error: e.Error, Size: e.RespSize, Type: shortType(e.ContentType),
		GQLErrors: e.GQLErrors, ReplayOf: e.ReplayOf, Tunnel: e.Tunnel,
	}
	if e.Tunnel {
		s.Type, s.Sent = "túnel", e.ReqSize
	}
	for _, op := range e.GQL {
		s.GQL = append(s.GQL, graphql.Brief{Name: op.Name, Type: op.Type})
	}
	return s
}

func shortType(ct string) string {
	ct = strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	switch {
	case ct == "":
		return ""
	case strings.Contains(ct, "json"):
		return "json"
	case strings.Contains(ct, "html"):
		return "html"
	case strings.Contains(ct, "javascript") || strings.Contains(ct, "ecmascript"):
		return "js"
	case strings.Contains(ct, "css"):
		return "css"
	case strings.HasPrefix(ct, "image/"):
		return "img"
	case strings.Contains(ct, "font"):
		return "font"
	case strings.Contains(ct, "event-stream"):
		return "sse"
	}
	if i := strings.Index(ct, "/"); i >= 0 {
		return ct[i+1:]
	}
	return ct
}
