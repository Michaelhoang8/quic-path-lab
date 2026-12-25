package console

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Michaelhoang8/quic-path-lab/internal/pathlab"
)

//go:embed web/*
var assets embed.FS
var identifier = regexp.MustCompile(`^[a-z]+-[0-9]{8}T[0-9]{6}-[a-f0-9]{12}$`)

type entry struct {
	ID        string             `json:"id"`
	Profile   pathlab.Profile    `json:"profile"`
	Status    string             `json:"status"`
	Result    *pathlab.Result    `json:"result,omitempty"`
	Directory string             `json:"-"`
	Journal   *pathlab.Journal   `json:"-"`
	Cancel    context.CancelFunc `json:"-"`
}

type Server struct {
	mu      sync.Mutex
	host    string
	csrf    string
	output  string
	entries map[string]*entry
	active  string
	live    int
	closed  bool
	drills  json.RawMessage
	workers sync.WaitGroup
}

func New(host, recorded, output string) (*Server, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return nil, err
	}
	s := &Server{host: host, csrf: hex.EncodeToString(value), output: output, entries: map[string]*entry{}}
	if raw, err := os.ReadFile(filepath.Join(recorded, "suite.json")); err == nil {
		var suite struct {
			RunIDs []string        `json:"run_ids"`
			Drills json.RawMessage `json:"boundary_drills"`
		}
		if json.Unmarshal(raw, &suite) != nil || len(suite.RunIDs) > 100 {
			return nil, errors.New("invalid_recorded_suite")
		}
		s.drills = suite.Drills
		for _, id := range suite.RunIDs {
			if !identifier.MatchString(id) {
				return nil, errors.New("invalid_recorded_identifier")
			}
			directory := filepath.Join(recorded, id)
			raw, err := os.ReadFile(filepath.Join(directory, "result.json"))
			if err != nil {
				return nil, err
			}
			var result pathlab.Result
			if json.Unmarshal(raw, &result) != nil || result.ID != id {
				return nil, errors.New("invalid_recorded_result")
			}
			s.entries[id] = &entry{ID: id, Profile: result.Profile, Status: "recorded", Result: &result, Directory: directory}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return s, nil
}

func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	if current := s.entries[s.active]; current != nil && current.Cancel != nil {
		current.Cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
func problem(w http.ResponseWriter, status int, code string) {
	respond(w, status, map[string]string{"error": code})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Host != s.host {
		problem(w, 403, "host_rejected")
		return
	}
	origin := "http://" + s.host
	if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin {
		problem(w, 403, "origin_rejected")
		return
	}
	if r.URL.RawQuery != "" {
		problem(w, 400, "query_parameters_not_supported")
		return
	}
	if r.Method == http.MethodPost {
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			problem(w, 415, "json_required")
			return
		}
		if r.Header.Get("Origin") != origin || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Lab-CSRF")), []byte(s.csrf)) != 1 {
			problem(w, 403, "request_token_required")
			return
		}
	} else if r.Method != http.MethodGet {
		problem(w, 405, "method_not_allowed")
		return
	}
	if r.URL.Path == "/api/state" && r.Method == http.MethodGet {
		s.mu.Lock()
		defer s.mu.Unlock()
		entries := make([]entry, 0, len(s.entries))
		for _, item := range s.entries {
			entries = append(entries, *item)
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
		respond(w, 200, map[string]any{"profiles": pathlab.Profiles(), "runs": entries, "active": s.active, "csrf": s.csrf, "boundary_drills": s.drills, "live_limit": 20, "live_used": s.live})
		return
	}
	if r.URL.Path == "/api/runs" && r.Method == http.MethodPost {
		s.start(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/runs/") {
		s.runRoute(w, r)
		return
	}
	if r.Method != http.MethodGet {
		problem(w, 404, "not_found")
		return
	}
	if r.URL.Path == "/pigeons" {
		// One closed file: everything it needs is inside it, and it can't fetch anything.
		raw, err := os.ReadFile(filepath.Join("pigeon", "index.html"))
		if err != nil {
			problem(w, 500, "asset_unavailable")
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; font-src data:; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(raw)
		return
	}
	names := map[string]string{"/": "index.html", "/app.js": "app.js", "/style.css": "style.css", "/fonts/Cut.woff2": "fonts/Cut.woff2", "/fonts/Text500.woff2": "fonts/Text500.woff2", "/fonts/Text800.woff2": "fonts/Text800.woff2"}
	name, ok := names[r.URL.Path]
	if !ok {
		problem(w, 404, "not_found")
		return
	}
	raw, err := assets.ReadFile("web/" + name)
	if err != nil {
		problem(w, 500, "asset_unavailable")
		return
	}
	kind := mime.TypeByExtension(filepath.Ext(name))
	if filepath.Ext(name) == ".woff2" {
		kind = "font/woff2"
	}
	w.Header().Set("Content-Type", kind)
	w.Write(raw)
}

func decodeBody(w http.ResponseWriter, r *http.Request, target any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		problem(w, 413, "body_too_large")
		return false
	}
	if pathlab.StrictObject(raw, target) != nil {
		problem(w, 400, "invalid_body")
		return false
	}
	return true
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Profile string `json:"profile"`
	}
	if !decodeBody(w, r, &request) {
		return
	}
	profile, err := pathlab.FindProfile(request.Profile)
	if err != nil {
		problem(w, 400, "unknown_profile")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		problem(w, 503, "server_stopping")
		return
	}
	if s.active != "" {
		problem(w, 409, "run_already_active")
		return
	}
	if s.live >= 20 {
		problem(w, 429, "session_run_limit")
		return
	}
	id := pathlab.NewRunID(profile.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	item := &entry{ID: id, Profile: profile, Status: "running", Directory: filepath.Join(s.output, id), Journal: pathlab.NewJournal(), Cancel: cancel}
	s.entries[id], s.active = item, id
	s.live++
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		result, err := pathlab.Run(ctx, profile, filepath.Join("runtime", "private", id), item.Directory, item.Journal)
		s.mu.Lock()
		defer s.mu.Unlock()
		cancelled := item.Status == "cancelling"
		cancel()
		item.Cancel = nil
		s.active = ""
		if err != nil {
			item.Status = "failed"
		} else {
			item.Result = &result
			item.Status = "finished"
		}
		if cancelled {
			item.Status = "cancelled"
		}
	}()
	respond(w, 202, map[string]string{"id": id})
}

func (s *Server) runRoute(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/runs/"), "/")
	if len(parts) < 1 || !identifier.MatchString(parts[0]) {
		problem(w, 404, "unknown_run")
		return
	}
	s.mu.Lock()
	original := s.entries[parts[0]]
	if original == nil {
		s.mu.Unlock()
		problem(w, 404, "unknown_run")
		return
	}
	item := *original
	if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
		defer s.mu.Unlock()
		var body struct{}
		if !decodeBody(w, r, &body) {
			return
		}
		if original.Status != "running" || original.Cancel == nil {
			problem(w, 409, "run_not_running")
			return
		}
		original.Status = "cancelling"
		original.Cancel()
		respond(w, 202, map[string]string{"status": "cancelling"})
		return
	}
	s.mu.Unlock()
	if r.Method != http.MethodGet {
		problem(w, 405, "method_not_allowed")
		return
	}
	if len(parts) == 1 {
		var events []pathlab.Event
		if item.Journal != nil {
			events = item.Journal.Snapshot()
		} else {
			file, err := os.Open(filepath.Join(item.Directory, "events.jsonl"))
			if err != nil {
				problem(w, 500, "events_unavailable")
				return
			}
			defer file.Close()
			decoder := json.NewDecoder(io.LimitReader(file, 32*1024*1024))
			for len(events) < 50000 {
				var event pathlab.Event
				err := decoder.Decode(&event)
				if err == io.EOF {
					break
				}
				if err != nil {
					problem(w, 500, "invalid_events")
					return
				}
				events = append(events, event)
			}
		}
		respond(w, 200, map[string]any{"run": item, "events": events})
		return
	}
	if item.Result == nil {
		problem(w, 409, "run_not_finished")
		return
	}
	if len(parts) == 2 && parts[1] == "export" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+item.ID+`.json"`)
		w.Header().Set("Content-Type", "application/json")
		http.ServeFile(w, r, filepath.Join(item.Directory, "result.json"))
		return
	}
	if len(parts) == 3 && parts[1] == "traces" {
		for _, trace := range item.Result.Traces {
			if parts[2] == trace.Path && filepath.Base(trace.Path) == trace.Path {
				w.Header().Set("Content-Disposition", `attachment; filename="`+trace.Path+`"`)
				w.Header().Set("Content-Type", "application/gzip")
				http.ServeFile(w, r, filepath.Join(item.Directory, "traces", trace.Path))
				return
			}
		}
	}
	problem(w, 404, "not_found")
}
