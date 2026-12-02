package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"
)

// ImportResult says what happened to each row of a CSV import.
type ImportResult struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Warnings []string `json:"warnings"`
}

var headerAliases = map[string]string{
	"title": "title", "name": "title", "summary": "title", "task": "title", "subject": "title",
	"status": "status", "state": "status", "column": "status", "stage": "status",
	"start": "start", "start date": "start", "begin": "start", "starts": "start",
	"due": "due", "due date": "due", "deadline": "due", "end": "due", "end date": "due", "finish": "due",
	"tags": "tags", "labels": "tags", "label": "tags",
	"assignee": "assignee", "owner": "assignee", "assigned to": "assignee",
	"description": "body", "body": "body", "notes": "body", "details": "body",
}

var statusAliases = map[string]string{
	"backlog": "backlog", "new": "backlog", "open": "backlog", "icebox": "backlog", "triage": "backlog",
	"todo": "todo", "to do": "todo", "to-do": "todo", "planned": "todo", "ready": "todo", "not started": "todo",
	"doing": "doing", "in progress": "doing", "in-progress": "doing", "started": "doing", "wip": "doing", "active": "doing", "in review": "doing",
	"done": "done", "complete": "done", "completed": "done", "closed": "done", "finished": "done", "resolved": "done",
}

var dateLayouts = []string{"2006-01-02", "2006/01/02", "02 Jan 2006", "2 Jan 2006", "Jan 2, 2006", "January 2, 2006", "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05"}

func normDate(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.Format("2006-01-02"), true
		}
	}
	return "", false
}

func detectDelimiter(head string) rune {
	line := head
	if i := strings.IndexAny(head, "\r\n"); i >= 0 {
		line = head[:i]
	}
	best, bestN := ',', strings.Count(line, ",")
	for _, d := range []rune{';', '\t'} {
		if n := strings.Count(line, string(d)); n > bestN {
			best, bestN = d, n
		}
	}
	return best
}

// ImportCSV adds one task per row. Headers are matched by name, not
// position, so exports from other tools work without editing. Rows whose
// title and due date already exist are skipped, so importing twice is safe.
func ImportCSV(s *Store, data []byte) (ImportResult, error) {
	res := ImportResult{Warnings: []string{}}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return res, fmt.Errorf("the file is empty")
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = detectDelimiter(string(data[:min(len(data), 2000)]))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if err != nil {
		return res, fmt.Errorf("could not read the header row: %w", err)
	}
	cols := map[string]int{}
	for i, h := range header {
		if f, ok := headerAliases[strings.ToLower(strings.TrimSpace(h))]; ok {
			if _, dup := cols[f]; !dup {
				cols[f] = i
			}
		}
	}
	if _, ok := cols["title"]; !ok {
		return res, fmt.Errorf("no title column found (looked for: title, name, summary, task, subject)")
	}
	existing, err := s.List()
	if err != nil {
		return res, err
	}
	seen := map[string]bool{}
	for _, t := range existing {
		seen[strings.ToLower(t.Title)+"|"+t.Due] = true
	}
	get := func(rec []string, f string) string {
		if i, ok := cols[f]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	row := 1
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		row++
		if err != nil {
			res.Skipped++
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: %v", row, err))
			continue
		}
		t := Task{Title: get(rec, "title"), Body: get(rec, "body"), Assignee: get(rec, "assignee")}
		if t.Title == "" {
			if strings.TrimSpace(strings.Join(rec, "")) != "" {
				res.Skipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: no title, skipped", row))
			}
			continue
		}
		st := strings.ToLower(get(rec, "status"))
		if st == "" {
			t.Status = "backlog"
		} else if m, ok := statusAliases[st]; ok {
			t.Status = m
		} else {
			t.Status = "backlog"
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: unknown status %q, put in backlog", row, st))
		}
		var ok bool
		if t.Start, ok = normDate(get(rec, "start")); !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: start date %q not understood, left empty", row, get(rec, "start")))
		}
		if t.Due, ok = normDate(get(rec, "due")); !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: due date %q not understood, left empty", row, get(rec, "due")))
		}
		if t.Start != "" && t.Due != "" && t.Due < t.Start {
			t.Start, t.Due = t.Due, t.Start
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: due was before start, swapped", row))
		}
		for _, g := range strings.FieldsFunc(get(rec, "tags"), func(r rune) bool { return r == ',' || r == ';' || r == '|' }) {
			if g = strings.TrimSpace(g); g != "" {
				t.Tags = append(t.Tags, g)
			}
		}
		key := strings.ToLower(t.Title) + "|" + t.Due
		if seen[key] {
			res.Skipped++
			continue
		}
		if _, err := s.Create(t); err != nil {
			res.Skipped++
			res.Warnings = append(res.Warnings, fmt.Sprintf("row %d: %v", row, err))
			continue
		}
		seen[key] = true
		res.Imported++
	}
	return res, nil
}
