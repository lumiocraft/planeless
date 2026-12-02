# Changelog

## 1.0.0
- Board and timeline views, one binary, embedded web UI.
- Tasks are markdown files in `tasks/`; SQLite index in `.planeless/index.db`.
- CSV import with header aliases, status mapping, delimiter detection, idempotent re-import.
- Keyboard-first UI, CLI commands `serve`, `add`, `ls`, `import`, `version`.
- Loopback-only Host check, content-type and Origin checks on writes.
