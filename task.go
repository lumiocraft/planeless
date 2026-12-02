package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Statuses are the board columns, in display order.
var Statuses = []string{"backlog", "todo", "doing", "done"}

// Task is one markdown file in the tasks folder.
type Task struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Status   string   `json:"status"`
	Start    string   `json:"start"`
	Due      string   `json:"due"`
	Assignee string   `json:"assignee"`
	Tags     []string `json:"tags"`
	Pos      float64  `json:"pos"`
	Body     string   `json:"body"`
}

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)
var dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func validStatus(s string) bool {
	for _, v := range Statuses {
		if v == s {
			return true
		}
	}
	return false
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

// ParseTask reads a markdown task. Front matter is a small "key: value"
// block between --- lines. A file without front matter still loads: its
// first heading (or its file name) becomes the title and it lands in backlog.
func ParseTask(id string, data []byte) Task {
	t := Task{ID: id, Status: "backlog", Tags: []string{}}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.TrimPrefix(text, "\ufeff")
	body := text
	if strings.HasPrefix(text, "---\n") {
		rest := text[4:]
		end := strings.Index(rest, "\n---")
		if end >= 0 {
			after := rest[end+4:]
			if after == "" || strings.HasPrefix(after, "\n") {
				for _, line := range strings.Split(rest[:end], "\n") {
					k, v, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
					switch k {
					case "title":
						t.Title = v
					case "status":
						t.Status = strings.ToLower(v)
					case "start":
						t.Start = v
					case "due":
						t.Due = v
					case "assignee":
						t.Assignee = v
					case "pos":
						if f, err := strconv.ParseFloat(v, 64); err == nil {
							t.Pos = f
						}
					case "tags":
						for _, p := range strings.Split(v, ",") {
							if p = strings.TrimSpace(p); p != "" {
								t.Tags = append(t.Tags, p)
							}
						}
					}
				}
				body = strings.TrimPrefix(after, "\n")
			}
		}
	}
	t.Body = strings.TrimRight(strings.TrimLeft(body, "\n"), "\n")
	if !validStatus(t.Status) {
		t.Status = "backlog"
	}
	if t.Title == "" {
		for _, line := range strings.Split(t.Body, "\n") {
			if h := strings.TrimSpace(strings.TrimLeft(line, "#")); strings.HasPrefix(line, "#") && h != "" {
				t.Title = h
				break
			}
		}
	}
	if t.Title == "" {
		t.Title = id
	}
	if !dateRe.MatchString(t.Start) {
		t.Start = ""
	}
	if !dateRe.MatchString(t.Due) {
		t.Due = ""
	}
	return t
}

// Render writes the task back as a markdown file.
func (t Task) Render() []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", oneLine(t.Title))
	fmt.Fprintf(&b, "status: %s\n", t.Status)
	if t.Start != "" {
		fmt.Fprintf(&b, "start: %s\n", t.Start)
	}
	if t.Due != "" {
		fmt.Fprintf(&b, "due: %s\n", t.Due)
	}
	if t.Assignee != "" {
		fmt.Fprintf(&b, "assignee: %s\n", oneLine(t.Assignee))
	}
	if len(t.Tags) > 0 {
		clean := make([]string, 0, len(t.Tags))
		for _, g := range t.Tags {
			if g = strings.TrimSpace(strings.ReplaceAll(oneLine(g), ",", " ")); g != "" {
				clean = append(clean, g)
			}
		}
		if len(clean) > 0 {
			fmt.Fprintf(&b, "tags: %s\n", strings.Join(clean, ", "))
		}
	}
	fmt.Fprintf(&b, "pos: %s\n", strconv.FormatFloat(t.Pos, 'f', -1, 64))
	b.WriteString("---\n")
	if t.Body != "" {
		b.WriteString("\n")
		b.WriteString(strings.TrimRight(t.Body, "\n"))
		b.WriteString("\n")
	}
	return []byte(b.String())
}

func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-")
	}
	if out == "" {
		out = "task"
	}
	return out
}
