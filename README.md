# planeless

A kanban board and a timeline in one binary. Tasks are plain markdown files you can edit, grep and commit. No server to install, no account, no database to set up.

Planeless is for people who want a board like the big project tools without running one. Point it at a folder and go.

## The problem

Your tasks live in a spreadsheet export. You want a board and a timeline, and you do not want to host anything. Planeless reads the CSV as it is, with its odd headers and statuses, and turns every row into a file.

![CSV in, planeless import out](docs/01-input.png)

## Use it

```
planeless import tasks.csv    # one markdown file per row, in ./tasks
planeless                     # serves http://127.0.0.1:7878
planeless add "Write docs" --status todo --due 2026-12-09
planeless ls
```

Build from source (Go 1.26+, no C compiler needed):

```
git clone https://github.com/lumiocraft/planeless
cd planeless && go build -o planeless .
```

![Board with the cursor on a card](docs/02-board.png)

![Timeline with a today marker](docs/03-timeline.png)

## Keys

| Key | Action |
| --- | --- |
| h j k l / arrows | move the cursor |
| H / L | move the card to the previous / next column |
| J / K | reorder inside a column |
| 1 2 3 4 | set column: backlog, todo, doing, done |
| n | new task |
| e | edit |
| dd | delete (moves the file to `tasks/.trash`) |
| t | switch board and timeline |
| / | filter |
| ? | key help |

## Files

Each task is `tasks/<id>.md`:

```
---
title: Design onboarding flow
status: doing
start: 2026-11-23
due: 2026-12-04
assignee: maya
tags: ux, onboarding
pos: 2
---
Wireframes first, then clickable prototype.
```

The SQLite index in `.planeless/index.db` is a cache and is gitignored. Edit a file by hand and the change shows on the next load.

## CSV import

Headers are matched by alias (Name, Title, Summary; State, Status; Start Date; Due Date, Deadline; Labels, Tags; Owner, Assignee; Notes, Description). Statuses such as Closed, In Progress, To Do map to the four columns, and unknown ones go to backlog with a warning. Comma, semicolon and tab delimiters and a BOM are detected. Dates are normalised, and a due date before the start date is swapped. Importing the same file twice does not duplicate tasks (matched by title and due date).

## Security

The server accepts only loopback Host headers, only JSON or CSV bodies on writes, and only browser Origins that match the Host. Bodies are capped at 8 MB.

## Limits

- Single user, local use. No accounts, no sync, no comments.
- The UI was tested in headless Chrome on Linux. The Windows and macOS builds compile in CI but were not run by hand.
- Timeline is read only. Edit dates in the edit dialog.

## Tests

`go test ./...` runs 15 tests (store, front matter, CSV import, HTTP checks). CI also runs `go vet`, `gofmt` and cross-builds for Linux, macOS and Windows.

MIT licensed.

---

Made by Lumiocraft - https://github.com/lumiocraft
