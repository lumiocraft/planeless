package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestParseRenderRoundTrip(t *testing.T) {
	in := Task{ID: "x", Title: "Ship it", Status: "doing", Start: "2026-03-01", Due: "2026-03-09", Assignee: "sam", Tags: []string{"api", "urgent"}, Pos: 2.5, Body: "Notes: with colon\n\n- one\n- two"}
	out := ParseTask("x", in.Render())
	if out.Title != in.Title || out.Status != "doing" || out.Start != in.Start || out.Due != in.Due || out.Assignee != "sam" || out.Pos != 2.5 {
		t.Fatalf("round trip lost fields: %+v", out)
	}
	if strings.Join(out.Tags, ",") != "api,urgent" || out.Body != in.Body {
		t.Fatalf("tags or body changed: %+v", out)
	}
}

func TestParsePlainMarkdownWithoutFrontMatter(t *testing.T) {
	got := ParseTask("notes", []byte("# Plan the launch\n\nsome text\n"))
	if got.Title != "Plan the launch" || got.Status != "backlog" {
		t.Fatalf("got %+v", got)
	}
	got = ParseTask("bare-file", []byte("just words"))
	if got.Title != "bare-file" {
		t.Fatalf("title fallback: %+v", got)
	}
}

func TestParseRejectsBadValues(t *testing.T) {
	got := ParseTask("a", []byte("---\ntitle: T\nstatus: nonsense\ndue: tomorrow\n---\n"))
	if got.Status != "backlog" || got.Due != "" {
		t.Fatalf("bad values kept: %+v", got)
	}
}

func TestTitleWithNewlineCannotInjectFields(t *testing.T) {
	s := newStore(t)
	c, err := s.Create(Task{Title: "Hello\nstatus: done", Status: "todo"})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(c.ID)
	if got.Status != "todo" {
		t.Fatalf("newline in title changed status: %+v", got)
	}
}

func TestCreateUpdateDeleteAndTrash(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(Task{Title: "Write docs", Status: "todo"})
	b, _ := s.Create(Task{Title: "Write docs", Status: "todo"})
	if a.ID == b.ID || b.ID != "write-docs-2" {
		t.Fatalf("ids should be unique: %s %s", a.ID, b.ID)
	}
	if b.Pos <= a.Pos {
		t.Fatalf("new task should land after the last one: %v %v", a.Pos, b.Pos)
	}
	up, err := s.Update(a.ID, func(x *Task) { x.Status = "done" })
	if err != nil || up.Status != "done" {
		t.Fatalf("update: %v %+v", err, up)
	}
	if err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.tdir, ".trash", b.ID+".md")); err != nil {
		t.Fatalf("deleted task should sit in .trash: %v", err)
	}
	if _, err := s.Get(b.ID); err != ErrNotFound {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestValidation(t *testing.T) {
	s := newStore(t)
	for _, bad := range []Task{
		{Title: "  "},
		{Title: "x", Status: "later"},
		{Title: "x", Due: "01/02/2026"},
		{Title: "x", Start: "2026-05-02", Due: "2026-05-01"},
	} {
		if _, err := s.Create(bad); err == nil {
			t.Errorf("expected an error for %+v", bad)
		}
	}
}

func TestEditingAFileByHandUpdatesTheIndex(t *testing.T) {
	s := newStore(t)
	s.Create(Task{Title: "Alpha", Status: "todo"})
	os.WriteFile(filepath.Join(s.tdir, "beta.md"), []byte("---\ntitle: Beta\nstatus: doing\ndue: 2026-04-01\n---\nhand written\n"), 0o644)
	list, _ := s.List()
	if len(list) != 2 {
		t.Fatalf("hand-made file not picked up: %d", len(list))
	}
	os.Remove(filepath.Join(s.tdir, "alpha.md"))
	list, _ = s.List()
	if len(list) != 1 || list[0].ID != "beta" || list[0].Due != "2026-04-01" {
		t.Fatalf("removal not reflected: %+v", list)
	}
}

func TestIndexSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s, _ := OpenStore(dir)
	s.Create(Task{Title: "Keep me", Status: "doing"})
	s.Close()
	s2, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	list, _ := s2.List()
	if len(list) != 1 || list[0].Title != "Keep me" {
		t.Fatalf("lost after restart: %+v", list)
	}
}

func TestPathTraversalIDsRefused(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"../x", "a/b", "..", ".trash", ""} {
		if _, err := s.Update(id, func(*Task) {}); err == nil {
			t.Errorf("update accepted %q", id)
		}
		if err := s.Delete(id); err == nil {
			t.Errorf("delete accepted %q", id)
		}
	}
}

const sampleCSV = "Name,State,Start Date,Due Date,Labels,Owner,Notes\n" +
	"Design login,In Progress,2026-03-02,2026-03-06,\"ui, auth\",maya,\"Wireframes first, then build\"\n" +
	"Write tests,To Do,,2026-03-10,qa,,\n" +
	"Old bug,Closed,2026-02-01,2026-02-03,,,\n" +
	",,,,,,\n" +
	"Odd status,Waiting,,,,,\n" +
	"Reversed,todo,2026-04-10,2026-04-01,,,\n" +
	"Bad date,todo,soon,,,,\n"

func TestImportCSV(t *testing.T) {
	s := newStore(t)
	res, err := ImportCSV(s, []byte(sampleCSV))
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 6 || res.Skipped != 0 {
		t.Fatalf("imported %d skipped %d warnings %v", res.Imported, res.Skipped, res.Warnings)
	}
	list, _ := s.List()
	by := map[string]Task{}
	for _, x := range list {
		by[x.Title] = x
	}
	d := by["Design login"]
	if d.Status != "doing" || d.Due != "2026-03-06" || d.Assignee != "maya" || len(d.Tags) != 2 || !strings.Contains(d.Body, "Wireframes first, then build") {
		t.Fatalf("design login wrong: %+v", d)
	}
	if by["Old bug"].Status != "done" || by["Odd status"].Status != "backlog" {
		t.Fatalf("status mapping wrong")
	}
	r := by["Reversed"]
	if r.Start != "2026-04-01" || r.Due != "2026-04-10" {
		t.Fatalf("dates not swapped: %+v", r)
	}
	if by["Bad date"].Start != "" {
		t.Fatalf("bad date kept")
	}
	if len(res.Warnings) != 3 {
		t.Fatalf("want 3 warnings (status, swap, date), got %v", res.Warnings)
	}
}

func TestImportTwiceDoesNotDuplicate(t *testing.T) {
	s := newStore(t)
	ImportCSV(s, []byte(sampleCSV))
	res, _ := ImportCSV(s, []byte(sampleCSV))
	if res.Imported != 0 || res.Skipped != 6 {
		t.Fatalf("second import should skip all: %+v", res)
	}
}

func TestImportSemicolonAndBOM(t *testing.T) {
	s := newStore(t)
	data := "\xef\xbb\xbfTitle;Status;Due\nOne;done;2026-01-05\nTwo;todo;5 Feb 2026\n"
	res, err := ImportCSV(s, []byte(data))
	if err != nil || res.Imported != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	list, _ := s.List()
	for _, x := range list {
		if x.Title == "Two" && x.Due != "2026-02-05" {
			t.Fatalf("text date not parsed: %+v", x)
		}
	}
}

func TestImportNeedsTitleColumn(t *testing.T) {
	s := newStore(t)
	if _, err := ImportCSV(s, []byte("foo,bar\n1,2\n")); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := ImportCSV(s, []byte("")); err == nil {
		t.Fatal("expected an error for empty file")
	}
}

// ---- HTTP ----

func do(h http.Handler, method, path, ctype, body, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAPIFlow(t *testing.T) {
	s := newStore(t)
	h := NewServer(s, "127.0.0.1:7878")
	const host = "127.0.0.1:7878"
	w := do(h, "POST", "/api/tasks", "application/json", `{"title":"First","status":"todo","due":"2026-06-01"}`, host)
	if w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var c Task
	json.Unmarshal(w.Body.Bytes(), &c)
	w = do(h, "PATCH", "/api/tasks/"+c.ID, "application/json", `{"status":"doing","tags":["a","b"]}`, host)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"doing"`) {
		t.Fatalf("patch: %d %s", w.Code, w.Body)
	}
	w = do(h, "GET", "/api/tasks", "", "", host)
	var list struct{ Tasks []Task }
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].Status != "doing" || len(list.Tasks[0].Tags) != 2 {
		t.Fatalf("list: %s", w.Body)
	}
	if w = do(h, "PATCH", "/api/tasks/"+c.ID, "application/json", `{"status":"nope"}`, host); w.Code != 400 {
		t.Fatalf("bad status should be 400, got %d", w.Code)
	}
	if w = do(h, "PATCH", "/api/tasks/missing", "application/json", `{}`, host); w.Code != 404 {
		t.Fatalf("missing should be 404, got %d", w.Code)
	}
	if w = do(h, "DELETE", "/api/tasks/"+c.ID, "", "", host); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	w = do(h, "POST", "/api/import", "text/csv", sampleCSV, host)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"imported":6`) {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if w = do(h, "GET", "/", "", "", host); w.Code != 200 || !strings.Contains(w.Body.String(), "planeless") {
		t.Fatalf("index: %d", w.Code)
	}
}

func TestLocalGuards(t *testing.T) {
	s := newStore(t)
	h := NewServer(s, "127.0.0.1:7878")
	if w := do(h, "GET", "/api/tasks", "", "", "evil.example.com"); w.Code != 403 {
		t.Errorf("foreign Host should be refused (DNS rebinding), got %d", w.Code)
	}
	if w := do(h, "POST", "/api/tasks", "text/plain", `{"title":"x"}`, "127.0.0.1:7878"); w.Code != 415 {
		t.Errorf("text/plain write should be refused, got %d", w.Code)
	}
	r := httptest.NewRequest("POST", "/api/tasks", bytes.NewBufferString(`{"title":"x"}`))
	r.Host = "127.0.0.1:7878"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://evil.example.com")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("cross-origin write should be refused, got %d", w.Code)
	}
	list, _ := s.List()
	if len(list) != 0 {
		t.Errorf("refused requests must not create tasks")
	}
}
