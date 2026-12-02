package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

var version = "1.0.0"

const usage = `planeless %s: kanban and timeline in one binary. Tasks are markdown files.

Usage:
  planeless [serve] [--dir DIR] [--addr 127.0.0.1:7878]   open the board in your browser
  planeless add "Title" [--status todo] [--start D] [--due D] [--tags a,b] [--dir DIR]
  planeless ls [--dir DIR]
  planeless import tasks.csv [--dir DIR]
  planeless version
`

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		serve(args)
	case "add":
		add(args)
	case "ls":
		ls(args)
	case "import":
		importCmd(args)
	case "version", "--version":
		fmt.Println("planeless", version)
	case "help", "-h", "--help":
		fmt.Printf(usage, version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n"+usage, cmd, version)
		os.Exit(2)
	}
}

func open(dir string) *Store {
	s, err := OpenStore(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	return s
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", ".", "folder that holds tasks/")
	addr := fs.String("addr", "127.0.0.1:7878", "listen address")
	_ = fs.Parse(args)
	s := open(*dir)
	defer s.Close()
	srv := &http.Server{Addr: *addr, Handler: NewServer(s, *addr), ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("planeless %s: board at http://%s/  (tasks in %s/tasks)\n", version, *addr, *dir)
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func add(args []string) {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	dir := fs.String("dir", ".", "folder that holds tasks/")
	status := fs.String("status", "todo", "backlog, todo, doing or done")
	start := fs.String("start", "", "start date YYYY-MM-DD")
	due := fs.String("due", "", "due date YYYY-MM-DD")
	tags := fs.String("tags", "", "comma separated tags")
	// allow the title before or after flags
	var title []string
	var rest []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			rest = append(rest, args[i])
			if !strings.Contains(args[i], "=") && i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
		} else {
			title = append(title, args[i])
		}
	}
	_ = fs.Parse(rest)
	if len(title) == 0 {
		fmt.Fprintln(os.Stderr, `usage: planeless add "Title" [flags]`)
		os.Exit(2)
	}
	t := Task{Title: strings.Join(title, " "), Status: *status, Start: *start, Due: *due}
	for _, g := range strings.Split(*tags, ",") {
		if g = strings.TrimSpace(g); g != "" {
			t.Tags = append(t.Tags, g)
		}
	}
	s := open(*dir)
	defer s.Close()
	out, err := s.Create(t)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Printf("added tasks/%s.md (%s)\n", out.ID, out.Status)
}

func ls(args []string) {
	fs := flag.NewFlagSet("ls", flag.ExitOnError)
	dir := fs.String("dir", ".", "folder that holds tasks/")
	_ = fs.Parse(args)
	s := open(*dir)
	defer s.Close()
	ts, err := s.List()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	for _, t := range ts {
		due := t.Due
		if due == "" {
			due = "-"
		}
		fmt.Printf("%-8s %-10s %s\n", t.Status, due, t.Title)
	}
}

func importCmd(args []string) {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dir := fs.String("dir", ".", "folder that holds tasks/")
	var files, rest []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			rest = append(rest, args[i])
			if !strings.Contains(args[i], "=") && i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
		} else {
			files = append(files, args[i])
		}
	}
	_ = fs.Parse(rest)
	if len(files) != 1 {
		fmt.Fprintln(os.Stderr, "usage: planeless import tasks.csv [--dir DIR]")
		os.Exit(2)
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	s := open(*dir)
	defer s.Close()
	res, err := ImportCSV(s, data)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Printf("imported %d, skipped %d\n", res.Imported, res.Skipped)
	for _, w := range res.Warnings {
		fmt.Println("  note:", w)
	}
}
