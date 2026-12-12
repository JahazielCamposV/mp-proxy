package inspector

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/JahazielCamposV/mp-proxy/internal/config"
)

func postReplay(t *testing.T, base string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(payload)
	resp, err := http.Post(base+"/api/replay", "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	raw, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("bad JSON %q: %v", raw, err)
	}
	return resp.StatusCode, out
}

func TestReplayResponseShapeAndEntry(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		io.WriteString(w, "short and stout")
	}))
	defer up.Close()
	ui, store := newTestInspector(t, config.Config{All: true}, "")

	code, out := postReplay(t, ui.URL, map[string]any{"method": "get", "url": up.URL + "/tea", "replayOf": 7})
	if code != 200 || len(out) != 2 || out["status"] != float64(418) {
		t.Fatalf("code=%d out=%v", code, out)
	}
	e, ok := store.Get(int64(out["id"].(float64)))
	if !ok || e.ReplayOf != 7 || e.Path != "/tea" || e.RespBody != "short and stout" {
		t.Fatalf("entry %+v ok=%v", e, ok)
	}
}

func TestReplayConcurrentReturnsOwnRow(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.URL.Path)
	}))
	defer up.Close()
	ui, store := newTestInspector(t, config.Config{All: true}, "")

	var wg sync.WaitGroup
	errs := make(chan string, 40)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := fmt.Sprintf("/r%d", i)
			_, out := postReplay(t, ui.URL, map[string]any{"method": "GET", "url": up.URL + path, "replayOf": -1})
			e, ok := store.Get(int64(out["id"].(float64)))
			if !ok || e.Path != path {
				errs <- fmt.Sprintf("replay %s got row %+v", path, e)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for m := range errs {
		t.Error(m)
	}
}

func TestReplayRejectsNotInterceptedHost(t *testing.T) {
	ui, _ := newTestInspector(t, config.Config{All: true, Exclude: []string{"127.0.0.1"}}, "")
	code, out := postReplay(t, ui.URL, map[string]any{"method": "GET", "url": "http://127.0.0.1:1/x"})
	if code != 422 || out["error"] == nil {
		t.Fatalf("code=%d out=%v", code, out)
	}
}

func TestRulesAPIIncludesProxyAddr(t *testing.T) {
	ui, _ := newTestInspector(t, config.Config{All: true}, "127.0.0.1:8888")
	resp, err := http.Get(ui.URL + "/api/rules")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out["proxyAddr"] != "127.0.0.1:8888" {
		t.Fatalf("proxyAddr = %v in %v", out["proxyAddr"], out)
	}
	for _, k := range []string{"all", "filter", "exclude", "rules", "configPath"} {
		if _, ok := out[k]; !ok {
			t.Errorf("existing field %q is missing", k)
		}
	}
}
