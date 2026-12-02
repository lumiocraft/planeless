package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

//go:embed web/index.html
var indexHTML []byte

type Server struct {
	store    *Store
	loopback bool
	mux      *http.ServeMux
}

func NewServer(s *Store, addr string) *Server {
	host, _, _ := net.SplitHostPort(addr)
	ip := net.ParseIP(host)
	loop := host == "localhost" || (ip != nil && ip.IsLoopback())
	sv := &Server{store: s, loopback: loop, mux: http.NewServeMux()}
	sv.mux.HandleFunc("GET /{$}", sv.index)
	sv.mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	sv.mux.HandleFunc("GET /api/tasks", sv.list)
	sv.mux.HandleFunc("POST /api/tasks", sv.create)
	sv.mux.HandleFunc("PATCH /api/tasks/{id}", sv.patch)
	sv.mux.HandleFunc("DELETE /api/tasks/{id}", sv.remove)
	sv.mux.HandleFunc("POST /api/import", sv.importCSV)
	return sv
}

// ServeHTTP guards the local API against other web pages: the Host header
// must be a loopback name (blocks DNS rebinding), writes need a JSON or CSV
// content type (a plain cross-site form cannot send one), and a browser
// Origin must match the Host.
func (sv *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if sv.loopback {
		h := r.Host
		if hn, _, err := net.SplitHostPort(h); err == nil {
			h = hn
		}
		h = strings.Trim(h, "[]")
		if ip := net.ParseIP(h); !(h == "localhost" || (ip != nil && ip.IsLoopback())) {
			http.Error(w, "bad host", http.StatusForbidden)
			return
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || u.Host != r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if r.Method != http.MethodDelete && !strings.HasPrefix(ct, "application/json") && !strings.HasPrefix(ct, "text/csv") {
			http.Error(w, "content type must be application/json or text/csv", http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	sv.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, ErrNotFound) {
		code = http.StatusNotFound
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (sv *Server) index(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'")
	_, _ = w.Write(indexHTML)
}

func (sv *Server) list(w http.ResponseWriter, r *http.Request) {
	ts, err := sv.store.List()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"tasks": ts, "statuses": Statuses})
}

func (sv *Server) create(w http.ResponseWriter, r *http.Request) {
	var t Task
	if err := json.NewDecoder(r.Body).Decode(&t); err != nil {
		fail(w, errors.New("invalid JSON"))
		return
	}
	out, err := sv.store.Create(t)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 201, out)
}

func (sv *Server) patch(w http.ResponseWriter, r *http.Request) {
	var p map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		fail(w, errors.New("invalid JSON"))
		return
	}
	var bad error
	str := func(k string, dst *string) {
		if raw, ok := p[k]; ok {
			if err := json.Unmarshal(raw, dst); err != nil {
				bad = errors.New(k + " must be a string")
			}
		}
	}
	out, err := sv.store.Update(r.PathValue("id"), func(t *Task) {
		str("title", &t.Title)
		str("status", &t.Status)
		str("start", &t.Start)
		str("due", &t.Due)
		str("assignee", &t.Assignee)
		str("body", &t.Body)
		if raw, ok := p["tags"]; ok {
			var tags []string
			if err := json.Unmarshal(raw, &tags); err != nil {
				bad = errors.New("tags must be a list of strings")
			} else {
				t.Tags = tags
			}
		}
		if raw, ok := p["pos"]; ok {
			if err := json.Unmarshal(raw, &t.Pos); err != nil {
				bad = errors.New("pos must be a number")
			}
		}
	})
	if bad != nil {
		fail(w, bad)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (sv *Server) remove(w http.ResponseWriter, r *http.Request) {
	if err := sv.store.Delete(r.PathValue("id")); err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (sv *Server) importCSV(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		fail(w, errors.New("could not read the upload"))
		return
	}
	res, err := ImportCSV(sv.store, data)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, res)
}
