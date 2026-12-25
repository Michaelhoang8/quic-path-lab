package console

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testServer(t *testing.T) *Server {
	t.Helper()
	root := t.TempDir()
	app, err := New("127.0.0.1:8851", filepath.Join(root, "recorded"), filepath.Join(root, "live"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return app
}

func exchange(app *Server, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://127.0.0.1:8851"+path, strings.NewReader(body))
	if method == "POST" {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://127.0.0.1:8851")
		request.Header.Set("X-Lab-CSRF", app.csrf)
	}
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	return response
}

// The pigeon page is read from the repository's top folder, where the program is run from.
func TestPigeonPageIsClosed(t *testing.T) {
	app := testServer(t)
	t.Chdir(filepath.Join("..", ".."))
	response := exchange(app, "GET", "/pigeons", "")
	policy := response.Header().Get("Content-Security-Policy")
	if response.Code != 200 || !strings.Contains(response.Body.String(), "Send more pigeons") || !strings.HasPrefix(policy, "default-src 'none'") {
		t.Fatalf("status=%d policy=%q", response.Code, policy)
	}
	font := exchange(app, "GET", "/fonts/Cut.woff2", "")
	if font.Code != 200 || font.Header().Get("Content-Type") != "font/woff2" || font.Body.String()[:4] != "wOF2" {
		t.Fatalf("font status=%d", font.Code)
	}
}

func TestHTTPBoundaryMatrix(t *testing.T) {
	app := testServer(t)
	cases := []struct {
		name, method, path, body string
		status                   int
	}{
		{"state", "GET", "/api/state", "", 200},
		{"index", "GET", "/", "", 200},
		{"unknown", "GET", "/unknown", "", 404},
		{"unknown_run", "GET", "/api/runs/baseline-20261129T000000-0123456789ab", "", 404},
		{"path_traversal", "GET", "/api/runs/../../go.mod", "", 404},
		{"encoded_traversal", "GET", "/api/runs/%2e%2e%2fgo.mod", "", 404},
		{"query_destination", "GET", "/api/state?target=example.com", "", 400},
		{"unsupported_method", "DELETE", "/api/state", "", 405},
		{"unknown_profile", "POST", "/api/runs", `{"profile":"internet"}`, 400},
		{"arbitrary_destination", "POST", "/api/runs", `{"profile":"baseline","target":"8.8.8.8"}`, 400},
		{"unbounded_delay", "POST", "/api/runs", `{"profile":"delay","delay_ms":99999999}`, 400},
		{"duplicate_key", "POST", "/api/runs", `{"profile":"baseline","profile":"loss"}`, 400},
		{"case_alias", "POST", "/api/runs", `{"Profile":"baseline"}`, 400},
		{"trailing_object", "POST", "/api/runs", `{"profile":"baseline"}{}`, 400},
		{"trailing_garbage", "POST", "/api/runs", `{"profile":"baseline"}x`, 400},
		{"null", "POST", "/api/runs", `null`, 400},
		{"oversized", "POST", "/api/runs", strings.Repeat(" ", 1025), 413},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := exchange(app, tc.method, tc.path, tc.body)
			if response.Code != tc.status {
				t.Fatalf("got %d want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if response.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal("missing nosniff")
			}
		})
	}
}

func TestHostOriginAndCSRFBoundaries(t *testing.T) {
	app := testServer(t)
	cases := []struct {
		name, host, origin, token, contentType string
		status                                 int
	}{
		{"dns_rebinding", "attacker.example:8851", "http://127.0.0.1:8851", app.csrf, "application/json", 403},
		{"foreign_origin", "127.0.0.1:8851", "https://attacker.example", app.csrf, "application/json", 403},
		{"missing_origin", "127.0.0.1:8851", "", app.csrf, "application/json", 403},
		{"missing_token", "127.0.0.1:8851", "http://127.0.0.1:8851", "", "application/json", 403},
		{"wrong_token", "127.0.0.1:8851", "http://127.0.0.1:8851", "wrong", "application/json", 403},
		{"form_post", "127.0.0.1:8851", "http://127.0.0.1:8851", app.csrf, "application/x-www-form-urlencoded", 415},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "http://127.0.0.1:8851/api/runs", strings.NewReader(`{"profile":"baseline"}`))
			request.Host = tc.host
			request.Header.Set("Origin", tc.origin)
			request.Header.Set("X-Lab-CSRF", tc.token)
			request.Header.Set("Content-Type", tc.contentType)
			response := httptest.NewRecorder()
			app.ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatal(response.Code, response.Body.String())
			}
		})
	}
}

func TestConcurrentRunAdmissionAndCancellation(t *testing.T) {
	app := testServer(t)
	var workers sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 8)
	for i := 0; i < 8; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			responses <- exchange(app, "POST", "/api/runs", `{"profile":"blackhole"}`)
		}()
	}
	workers.Wait()
	close(responses)
	accepted, conflicts := 0, 0
	id := ""
	for response := range responses {
		if response.Code == 202 {
			accepted++
			var value map[string]string
			json.Unmarshal(response.Body.Bytes(), &value)
			id = value["id"]
		} else if response.Code == 409 {
			conflicts++
		} else {
			t.Fatal(response.Code)
		}
	}
	if accepted != 1 || conflicts != 7 {
		t.Fatalf("admission accepted=%d conflicts=%d", accepted, conflicts)
	}
	if got := exchange(app, "POST", "/api/runs/"+id+"/cancel", `{}`).Code; got != 202 {
		t.Fatal(got)
	}
	app.Close()
	response := exchange(app, "GET", "/api/runs/"+id, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"status":"cancelled"`) {
		t.Fatal(response.Body.String())
	}
	if got := exchange(app, "POST", "/api/runs/"+id+"/cancel", `{}`).Code; got != 409 {
		t.Fatal(got)
	}
	if got := exchange(app, "POST", "/api/runs", `{"profile":"baseline"}`).Code; got != 503 {
		t.Fatal(got)
	}
}

func TestSessionRunLimit(t *testing.T) {
	app := testServer(t)
	app.live = 20
	if got := exchange(app, "POST", "/api/runs", `{"profile":"baseline"}`).Code; got != 429 {
		t.Fatal(got)
	}
}

func TestActualHTTPResultDownloadMatchesSavedBytes(t *testing.T) {
	app := testServer(t)
	server := httptest.NewServer(app)
	defer server.Close()
	app.host = strings.TrimPrefix(server.URL, "http://")
	request, _ := http.NewRequest("POST", server.URL+"/api/runs", strings.NewReader(`{"profile":"baseline"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", server.URL)
	request.Header.Set("X-Lab-CSRF", app.csrf)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]string
	json.NewDecoder(response.Body).Decode(&value)
	response.Body.Close()
	if response.StatusCode != 202 {
		t.Fatal(response.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		app.mu.Lock()
		active := app.active
		app.mu.Unlock()
		if active == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	response, err = server.Client().Get(server.URL + "/api/runs/" + value["id"] + "/export")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	saved, err := os.ReadFile(filepath.Join(app.output, value["id"], "result.json"))
	if err != nil || !bytes.Equal(saved, raw) {
		t.Fatal("download bytes differ from saved result")
	}
	if response.StatusCode != 200 || !strings.Contains(response.Header.Get("Content-Disposition"), "attachment") {
		t.Fatal(response.StatusCode)
	}
	var result struct {
		Passed bool   `json:"passed"`
		ID     string `json:"id"`
	}
	if json.Unmarshal(raw, &result) != nil || !result.Passed || result.ID != value["id"] {
		t.Fatal("invalid actual download")
	}
}
