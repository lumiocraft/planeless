package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	_ "modernc.org/sqlite"
)

// Store keeps markdown files as the source of truth and a SQLite index
// beside them for fast listing. Edit a file by hand and the index follows.
type Store struct {
	root string // folder that holds tasks/
	tdir string
	db   *sql.DB
	mu   sync.Mutex
}

var ErrNotFound = errors.New("task not found")

func OpenStore(root string) (*Store, error) {
	tdir := filepath.Join(root, "tasks")
	if err := os.MkdirAll(tdir, 0o755); err != nil {
		return nil, err
	}
	meta := filepath.Join(root, ".planeless")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		return nil, err
	}
	_ = os.WriteFile(filepath.Join(meta, ".gitignore"), []byte("index.db*\n"), 0o644)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(meta, "index.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS tasks(
		id TEXT PRIMARY KEY, title TEXT, status TEXT, start TEXT, due TEXT,
		assignee TEXT, tags TEXT, pos REAL, body TEXT, mtime INTEGER, size INTEGER)`)
	if err != nil {
		return nil, err
	}
	s := &Store{root: root, tdir: tdir, db: db}
	if _, err := s.Sync(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Sync reconciles the index with the files. It returns how many rows changed.
func (s *Store) Sync() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncLocked()
}

func (s *Store) syncLocked() (int, error) {
	entries, err := os.ReadDir(s.tdir)
	if err != nil {
		return 0, err
	}
	type seen struct{ mtime, size int64 }
	have := map[string]seen{}
	rows, err := s.db.Query(`SELECT id, mtime, size FROM tasks`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var id string
		var sv seen
		if err := rows.Scan(&id, &sv.mtime, &sv.size); err != nil {
			rows.Close()
			return 0, err
		}
		have[id] = sv
	}
	rows.Close()

	changed := 0
	onDisk := map[string]bool{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			continue
		}
		id := strings.TrimSuffix(name, ".md")
		if !idRe.MatchString(id) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		onDisk[id] = true
		cur := seen{info.ModTime().UnixNano(), info.Size()}
		if h, ok := have[id]; ok && h == cur {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.tdir, name))
		if err != nil {
			continue
		}
		t := ParseTask(id, data)
		if err := s.upsert(t, cur.mtime, cur.size); err != nil {
			return changed, err
		}
		changed++
	}
	for id := range have {
		if !onDisk[id] {
			if _, err := s.db.Exec(`DELETE FROM tasks WHERE id=?`, id); err != nil {
				return changed, err
			}
			changed++
		}
	}
	return changed, nil
}

func (s *Store) upsert(t Task, mtime, size int64) error {
	_, err := s.db.Exec(`INSERT INTO tasks(id,title,status,start,due,assignee,tags,pos,body,mtime,size)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET title=excluded.title,status=excluded.status,start=excluded.start,
		due=excluded.due,assignee=excluded.assignee,tags=excluded.tags,pos=excluded.pos,body=excluded.body,
		mtime=excluded.mtime,size=excluded.size`,
		t.ID, t.Title, t.Status, t.Start, t.Due, t.Assignee, strings.Join(t.Tags, ","), t.Pos, t.Body, mtime, size)
	return err
}

func (s *Store) List() ([]Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.syncLocked(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id,title,status,start,due,assignee,tags,pos,body FROM tasks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		var tags string
		if err := rows.Scan(&t.ID, &t.Title, &t.Status, &t.Start, &t.Due, &t.Assignee, &tags, &t.Pos, &t.Body); err != nil {
			return nil, err
		}
		t.Tags = []string{}
		for _, g := range strings.Split(tags, ",") {
			if g != "" {
				t.Tags = append(t.Tags, g)
			}
		}
		out = append(out, t)
	}
	order := map[string]int{}
	for i, st := range Statuses {
		order[st] = i
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if order[a.Status] != order[b.Status] {
			return order[a.Status] < order[b.Status]
		}
		if a.Pos != b.Pos {
			return a.Pos < b.Pos
		}
		return a.ID < b.ID
	})
	return out, rows.Err()
}

func (s *Store) Get(id string) (Task, error) {
	list, err := s.List()
	if err != nil {
		return Task{}, err
	}
	for _, t := range list {
		if t.ID == id {
			return t, nil
		}
	}
	return Task{}, ErrNotFound
}

func (s *Store) writeFile(t Task) error {
	final := filepath.Join(s.tdir, t.ID+".md")
	tmp := final + ".tmp"
	if err := os.WriteFile(tmp, t.Render(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, final)
}

func (s *Store) maxPos(status string) float64 {
	var m sql.NullFloat64
	_ = s.db.QueryRow(`SELECT MAX(pos) FROM tasks WHERE status=?`, status).Scan(&m)
	if m.Valid {
		return m.Float64
	}
	return 0
}

func validate(t *Task) error {
	t.Title = oneLine(t.Title)
	if t.Title == "" {
		return errors.New("title is required")
	}
	if t.Status == "" {
		t.Status = "backlog"
	}
	if !validStatus(t.Status) {
		return fmt.Errorf("status must be one of %s", strings.Join(Statuses, ", "))
	}
	if t.Start != "" && !dateRe.MatchString(t.Start) {
		return errors.New("start must be YYYY-MM-DD")
	}
	if t.Due != "" && !dateRe.MatchString(t.Due) {
		return errors.New("due must be YYYY-MM-DD")
	}
	if t.Start != "" && t.Due != "" && t.Due < t.Start {
		return errors.New("due is before start")
	}
	if t.Tags == nil {
		t.Tags = []string{}
	}
	return nil
}

// Create adds a task file. The id comes from the title and never overwrites.
func (s *Store) Create(t Task) (Task, error) {
	if err := validate(&t); err != nil {
		return Task{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.syncLocked(); err != nil {
		return Task{}, err
	}
	base := slugify(t.Title)
	id := base
	for n := 2; ; n++ {
		if _, err := os.Stat(filepath.Join(s.tdir, id+".md")); os.IsNotExist(err) {
			break
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
	t.ID = id
	if t.Pos == 0 {
		t.Pos = s.maxPos(t.Status) + 1
	}
	if err := s.writeFile(t); err != nil {
		return Task{}, err
	}
	if _, err := s.syncLocked(); err != nil {
		return Task{}, err
	}
	return t, nil
}

// Update replaces the editable fields of an existing task.
func (s *Store) Update(id string, apply func(*Task)) (Task, error) {
	if !idRe.MatchString(id) {
		return Task{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(s.tdir, id+".md"))
	if err != nil {
		return Task{}, ErrNotFound
	}
	t := ParseTask(id, data)
	oldStatus := t.Status
	apply(&t)
	t.ID = id
	if err := validate(&t); err != nil {
		return Task{}, err
	}
	if t.Status != oldStatus && t.Pos == ParseTask(id, data).Pos {
		if _, err := s.syncLocked(); err != nil {
			return Task{}, err
		}
		t.Pos = s.maxPos(t.Status) + 1
	}
	if err := s.writeFile(t); err != nil {
		return Task{}, err
	}
	if _, err := s.syncLocked(); err != nil {
		return Task{}, err
	}
	return t, nil
}

// Delete moves the file into tasks/.trash so nothing is ever lost.
func (s *Store) Delete(id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	src := filepath.Join(s.tdir, id+".md")
	if _, err := os.Stat(src); err != nil {
		return ErrNotFound
	}
	trash := filepath.Join(s.tdir, ".trash")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(trash, id+".md")
	for n := 2; ; n++ {
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			break
		}
		dst = filepath.Join(trash, fmt.Sprintf("%s-%d.md", id, n))
	}
	if err := os.Rename(src, dst); err != nil {
		return err
	}
	_, err := s.syncLocked()
	return err
}
