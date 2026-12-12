package capture

import (
	"net/http"
	"testing"
)

func TestStoreEvictsOldestAndSearches(t *testing.T) {
	s := NewStore(2)
	a := &Entry{Method: "GET", URL: "https://a.com/one", ReqHeaders: http.Header{}}
	b := &Entry{Method: "POST", URL: "https://a.com/two", ReqBody: "needle", ReqHeaders: http.Header{}}
	c := &Entry{Method: "GET", URL: "https://a.com/three", ReqHeaders: http.Header{}}
	ch := s.Subscribe()
	defer s.Unsubscribe(ch)
	s.Add(a)
	s.Add(b)
	s.Add(c)
	if _, ok := s.Get(a.ID); ok {
		t.Error("the oldest entry must be evicted past the limit")
	}
	if got := s.Search("NEEDLE"); len(got) != 1 || got[0] != b.ID {
		t.Errorf("Search = %v, want [%d]", got, b.ID)
	}
	if n := len(s.Summaries()); n != 2 {
		t.Errorf("%d summaries, want 2", n)
	}
	if len(ch) == 0 {
		t.Error("subscribers must be notified")
	}
	s.Clear()
	if len(s.Summaries()) != 0 {
		t.Error("Clear empties the store")
	}
}

func TestStoreUpdateIsVisibleInGet(t *testing.T) {
	s := NewStore(10)
	e := &Entry{Method: "GET", URL: "https://a.com/x"}
	s.Add(e)
	s.Update(e, func() { e.Status, e.Done = 200, true })
	got, ok := s.Get(e.ID)
	if !ok || got.Status != 200 || !got.Done {
		t.Fatalf("got %+v ok=%v", got, ok)
	}
}

func TestBuildHAR(t *testing.T) {
	har := BuildHAR([]Entry{{Method: "GET", URL: "https://a.com/x?k=v", Status: 200, ContentType: "text/plain", RespBody: "ok", RespSize: 2, ReqHeaders: http.Header{}, RespHeaders: http.Header{}}})
	entries := har["log"].(map[string]any)["entries"].([]map[string]any)
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	qs := entries[0]["request"].(map[string]any)["queryString"].([]harNV)
	if len(qs) != 1 || qs[0].Name != "k" || qs[0].Value != "v" {
		t.Errorf("queryString = %v", qs)
	}
}
