// Package store owns the data directory: it creates vault/ and state/ and
// opens and migrates the SQLite database in state/.
//
// The database holds server state only and sits outside the vault, so it
// never enters jj history or backups. Everything under state/ is 0700 or 0600.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite" // pure-Go driver, registers "sqlite"
)

// DataDir is an opened data directory.
type DataDir struct {
	Path  string  // the data directory itself
	Vault string  // <data>/vault: the user's files, a jj repository
	State string  // <data>/state: SQLite and other server state
	Temp  string  // <data>/state/tmp: short-lived files, emptied at startup
	DB    *sql.DB // <data>/state/academia.db
}

// Open creates the data directory layout if it is missing and opens and
// migrates the database.
func Open(ctx context.Context, dir string) (*DataDir, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	d := &DataDir{
		Path:  abs,
		Vault: filepath.Join(abs, "vault"),
		State: filepath.Join(abs, "state"),
	}
	d.Temp = filepath.Join(d.State, "tmp")
	for _, p := range []string{d.Path, d.Vault, d.State} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", p, err)
		}
	}
	// Old versions are staged here per request. Anything left is from a crash.
	if err := os.RemoveAll(d.Temp); err != nil {
		return nil, err
	}
	if err := os.Mkdir(d.Temp, 0o700); err != nil {
		return nil, err
	}
	d.DB, err = OpenDB(ctx, filepath.Join(d.State, "academia.db"))
	if err != nil {
		return nil, err
	}
	return d, nil
}

// Close closes the database.
func (d *DataDir) Close() error { return d.DB.Close() }

// OpenDB opens the SQLite database at path and applies pending migrations.
// SQLite gives -wal and -shm the database file's mode, so creating it 0600
// first covers them. Files from older versions are tightened.
func OpenDB(ctx context.Context, path string) (*sql.DB, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if err := os.Chmod(p, 0o600); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("database permissions: %w", err)
		}
	}
	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)" +
		"&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate database: %w", err)
	}
	return db, nil
}

// migrations run in order and PRAGMA user_version counts those applied.
// Never edit a shipped migration, append a new one.
var migrations = []string{
	// 1: sessions and API keys, stored as hashes only.
	`CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		created_at INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	) STRICT;
	CREATE INDEX sessions_expires_at ON sessions (expires_at);

	CREATE TABLE api_keys (
		id           INTEGER PRIMARY KEY,
		name         TEXT    NOT NULL,
		token_hash   TEXT    NOT NULL UNIQUE,
		read_only    INTEGER NOT NULL CHECK (read_only IN (0, 1)),
		created_at   INTEGER NOT NULL,
		last_used_at INTEGER
	) STRICT;`,

	// 2: the vault index (rebuildable), edit leases and the change journal.
	`CREATE TABLE files (
		id       INTEGER PRIMARY KEY,
		path     TEXT    NOT NULL UNIQUE,
		name_key TEXT    NOT NULL, -- lower-case file name, .md dropped: for link resolution
		size     INTEGER NOT NULL,
		mtime    INTEGER NOT NULL, -- Unix nanoseconds
		hash     TEXT    NOT NULL,
		title    TEXT    NOT NULL
	) STRICT;
	CREATE INDEX files_name_key ON files (name_key);

	-- rowid = files.id. Binary files have an empty body: found by name only.
	-- No stemmer: queries match word prefixes instead, which also works
	-- while typing.
	CREATE VIRTUAL TABLE files_fts USING fts5 (
		path, title, body,
		tokenize = 'unicode61 remove_diacritics 2'
	);

	CREATE TABLE links (
		src        TEXT    NOT NULL, -- the note the link is in
		target     TEXT    NOT NULL, -- as written, without #fragment
		target_key TEXT    NOT NULL, -- lower-case last segment, .md dropped
		fragment   TEXT    NOT NULL, -- heading or page=N, without #
		embed      INTEGER NOT NULL CHECK (embed IN (0, 1)),
		seq        INTEGER NOT NULL  -- order within the note
	) STRICT;
	CREATE INDEX links_src ON links (src);
	CREATE INDEX links_target_key ON links (target_key);

	CREATE TABLE leases (
		path       TEXT    PRIMARY KEY,
		holder     TEXT    NOT NULL,
		expires_at INTEGER NOT NULL -- Unix milliseconds
	) STRICT;

	-- Changes made through the API since the last jj commit, to say who
	-- changed what in its message. Emptied by each commit.
	CREATE TABLE vault_changes (
		id    INTEGER PRIMARY KEY,
		at    INTEGER NOT NULL, -- Unix milliseconds
		actor TEXT    NOT NULL,
		op    TEXT    NOT NULL,
		path  TEXT    NOT NULL,
		dest  TEXT    NOT NULL,
		note  TEXT    NOT NULL
	) STRICT;`,

	// 3: the parsed schedules and the change feed for calendar sync.
	`CREATE TABLE schedules (
		path   TEXT    PRIMARY KEY,
		hash   TEXT    NOT NULL,
		parser INTEGER NOT NULL, -- parser version, so a newer one reads it again
		doc    TEXT    NOT NULL  -- JSON: title and courses
	) STRICT;

	-- Also what the change feed compares a new parse with, so it is not
	-- cleared by an index rebuild.
	CREATE TABLE schedule_items (
		id   TEXT    PRIMARY KEY,
		path TEXT    NOT NULL,
		seq  INTEGER NOT NULL, -- order in the file
		item TEXT    NOT NULL  -- JSON
	) STRICT;
	CREATE INDEX schedule_items_path ON schedule_items (path);

	-- Item changes, kept until every sync target has seen them.
	CREATE TABLE schedule_changes (
		seq  INTEGER PRIMARY KEY AUTOINCREMENT,
		at   INTEGER NOT NULL, -- Unix milliseconds
		id   TEXT    NOT NULL,
		kind TEXT    NOT NULL CHECK (kind IN ('added', 'changed', 'removed')),
		item TEXT    NOT NULL  -- JSON, after the change (before it for removed)
	) STRICT;

	CREATE TABLE sync_targets (
		name      TEXT    PRIMARY KEY,
		cursor    INTEGER NOT NULL, -- the last schedule_changes seq it has seen
		synced_at INTEGER NOT NULL  -- Unix milliseconds
	) STRICT;

	-- The calendar event each item maps to, per target.
	CREATE TABLE sync_events (
		target TEXT NOT NULL REFERENCES sync_targets (name) ON DELETE CASCADE,
		item   TEXT NOT NULL,
		event  TEXT NOT NULL,
		PRIMARY KEY (target, item)
	) STRICT;`,

	// 4: which learning session is open for each caller ("web" or
	// "key:<name>"). The sessions themselves are files in the vault.
	`CREATE TABLE session_bindings (
		actor   TEXT    PRIMARY KEY,
		session TEXT    NOT NULL, -- the session's folder name under Sessions/
		used_at INTEGER NOT NULL  -- Unix milliseconds, for the idle timeout
	) STRICT;`,
	// 5: what changed in the vault and who changed it, kept after commits
	// for the status tool, and when each API key connected over MCP.
	`CREATE TABLE vault_log (
		id    INTEGER PRIMARY KEY,
		at    INTEGER NOT NULL, -- Unix milliseconds
		actor TEXT    NOT NULL, -- "web", "key:<name>", "server" or "outside the app"
		op    TEXT    NOT NULL, -- a vault op, or "change" for one made outside the app
		path  TEXT    NOT NULL,
		dest  TEXT    NOT NULL
	) STRICT;
	CREATE INDEX vault_log_at ON vault_log (at);
	ALTER TABLE api_keys ADD COLUMN connected_at INTEGER; -- Unix seconds, the latest MCP connect
	ALTER TABLE api_keys ADD COLUMN last_here_at INTEGER; -- the latest connect before this visit`,
	// 6: single-use upload keys made over MCP, stored as hashes.
	`CREATE TABLE upload_keys (
		token_hash TEXT    PRIMARY KEY,
		key_id     INTEGER NOT NULL REFERENCES api_keys (id) ON DELETE CASCADE, -- the API key it acts for
		folder     TEXT    NOT NULL, -- uploads land in this folder or below it
		expires_at INTEGER NOT NULL  -- Unix seconds
	) STRICT;`,
	// 7: the web app's tabs and panes: one workspace with no session
	// entered (""), and one per learning session, by its id. current marks
	// the one entered.
	`CREATE TABLE workspaces (
		session TEXT    PRIMARY KEY,
		data    TEXT    NOT NULL, -- JSON: tabs, main and side
		version INTEGER NOT NULL,
		current INTEGER NOT NULL DEFAULT 0 CHECK (current IN (0, 1))
	) STRICT;
	CREATE UNIQUE INDEX workspaces_current ON workspaces (current) WHERE current = 1;`,
	// 8: the version of the index code that read each file, so a newer one
	// reads it again.
	`ALTER TABLE files ADD COLUMN parser INTEGER NOT NULL DEFAULT 0;`,
	// 9: search finds parts of files: a note's sections and a PDF's pages.
	// A file without text has one part, found by its name.
	`DROP TABLE files_fts;
	CREATE TABLE parts (
		id   INTEGER PRIMARY KEY,
		file INTEGER NOT NULL, -- files.id
		line INTEGER NOT NULL, -- first line, 0 if the part is not lines
		last INTEGER NOT NULL, -- last line
		page INTEGER NOT NULL  -- page of a PDF, 0 if the part is not one
	) STRICT;
	CREATE INDEX parts_file ON parts (file);

	-- rowid = parts.id. No stemmer: queries match word prefixes instead,
	-- which also works while typing.
	CREATE VIRTUAL TABLE parts_fts USING fts5 (
		path, title, head, body,
		tokenize = 'unicode61 remove_diacritics 2'
	);`,
}

func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this server (%d)", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}
