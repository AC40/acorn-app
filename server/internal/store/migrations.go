package store

import (
	"context"
	"database/sql"
	"fmt"
)

var migrations = []string{
	`
CREATE TABLE settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE devices (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	platform     TEXT NOT NULL,
	token_hash   TEXT NOT NULL UNIQUE,
	created_at   INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	computer     TEXT,
	push_token   TEXT
);

CREATE TABLE pairing_codes (
	code       TEXT PRIMARY KEY,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at    INTEGER
);

CREATE TABLE bots (
	id              TEXT PRIMARY KEY,
	handle          TEXT NOT NULL,
	name            TEXT NOT NULL,
	role            TEXT NOT NULL DEFAULT '',
	avatar          TEXT NOT NULL,
	instructions    TEXT NOT NULL DEFAULT '',
	brain           TEXT NOT NULL,
	permissions     TEXT NOT NULL,
	approval_preset TEXT NOT NULL,
	connection_ids  TEXT NOT NULL DEFAULT '[]',
	secret_ids      TEXT,
	thread_id       TEXT NOT NULL,
	token_gen       INTEGER NOT NULL DEFAULT 1,
	last_read_seq   INTEGER NOT NULL DEFAULT 0,
	created_at      INTEGER NOT NULL,
	updated_at      INTEGER NOT NULL,
	last_activity_at INTEGER NOT NULL,
	deleted_at      INTEGER
);
CREATE UNIQUE INDEX bots_handle ON bots(handle) WHERE deleted_at IS NULL;

CREATE TABLE threads (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL,
	last_seq   INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE TABLE items (
	id         TEXT PRIMARY KEY,
	thread_id  TEXT NOT NULL REFERENCES threads(id),
	seq        INTEGER NOT NULL,
	turn_id    TEXT,
	kind       TEXT NOT NULL,
	author     TEXT NOT NULL,
	status     TEXT NOT NULL,
	text       TEXT,
	data       TEXT,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE (thread_id, seq)
);
CREATE INDEX items_thread_kind ON items(thread_id, kind, seq);

CREATE TABLE turns (
	id            TEXT PRIMARY KEY,
	thread_id     TEXT NOT NULL,
	bot_id        TEXT NOT NULL,
	trigger       TEXT NOT NULL,
	status        TEXT NOT NULL,
	brain         TEXT NOT NULL,
	input_item_id TEXT,
	started_at    INTEGER NOT NULL,
	finished_at   INTEGER,
	error         TEXT
);
CREATE INDEX turns_bot ON turns(bot_id, started_at);

CREATE TABLE runtime_sessions (
	bot_id     TEXT NOT NULL,
	harness    TEXT NOT NULL,
	brain      TEXT NOT NULL,
	session_id TEXT NOT NULL,
	updated_at INTEGER NOT NULL,
	PRIMARY KEY (bot_id, harness)
);

CREATE TABLE memories (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT,
	kind       TEXT NOT NULL,
	content    TEXT NOT NULL,
	pinned     INTEGER NOT NULL DEFAULT 0,
	source     TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX memories_bot ON memories(bot_id, kind);
CREATE VIRTUAL TABLE memories_fts USING fts5(content, content='memories', content_rowid='rowid', tokenize='porter unicode61');
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
	INSERT INTO memories_fts(rowid, content) VALUES (new.rowid, new.content);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
	INSERT INTO memories_fts(memories_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
END;
CREATE TRIGGER memories_au AFTER UPDATE OF content ON memories BEGIN
	INSERT INTO memories_fts(memories_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
	INSERT INTO memories_fts(rowid, content) VALUES (new.rowid, new.content);
END;

CREATE TABLE routines (
	id          TEXT PRIMARY KEY,
	bot_id      TEXT NOT NULL,
	name        TEXT NOT NULL,
	prompt      TEXT NOT NULL,
	schedule    TEXT NOT NULL,
	enabled     INTEGER NOT NULL,
	notify      TEXT NOT NULL,
	created_by  TEXT NOT NULL,
	last_run_at INTEGER,
	next_run_at INTEGER,
	last_status TEXT,
	created_at  INTEGER NOT NULL,
	updated_at  INTEGER NOT NULL
);
CREATE INDEX routines_bot ON routines(bot_id);

CREATE TABLE routine_runs (
	id            TEXT PRIMARY KEY,
	routine_id    TEXT NOT NULL,
	started_at    INTEGER NOT NULL,
	finished_at   INTEGER,
	status        TEXT NOT NULL,
	item_id       TEXT,
	scheduled_for INTEGER NOT NULL
);
CREATE INDEX routine_runs_routine ON routine_runs(routine_id, started_at);

CREATE TABLE approval_rules (
	id          TEXT PRIMARY KEY,
	bot_id      TEXT,
	match       TEXT NOT NULL,
	action      TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	created_at  INTEGER NOT NULL,
	hits        INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE approval_requests (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL,
	thread_id  TEXT NOT NULL,
	item_id    TEXT NOT NULL DEFAULT '',
	turn_id    TEXT NOT NULL DEFAULT '',
	title      TEXT NOT NULL,
	kind       TEXT NOT NULL,
	server     TEXT NOT NULL DEFAULT '',
	tool       TEXT NOT NULL DEFAULT '',
	input      TEXT,
	preview    TEXT,
	risk       TEXT NOT NULL,
	options    TEXT NOT NULL,
	state      TEXT NOT NULL,
	decided_by TEXT,
	rule_id    TEXT,
	answer     TEXT,
	created_at INTEGER NOT NULL,
	decided_at INTEGER,
	expires_at INTEGER NOT NULL
);
CREATE INDEX approval_requests_state ON approval_requests(state, created_at);

CREATE TABLE secrets (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL UNIQUE,
	label        TEXT NOT NULL,
	description  TEXT NOT NULL DEFAULT '',
	bot_ids      TEXT,
	sealed       BLOB NOT NULL,
	value_hint   TEXT NOT NULL,
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL,
	last_used_at INTEGER,
	use_count    INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE connections (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	config       TEXT NOT NULL,
	bot_ids      TEXT,
	status       TEXT NOT NULL,
	auth         TEXT NOT NULL,
	tools        TEXT NOT NULL DEFAULT '[]',
	last_error   TEXT,
	oauth_sealed BLOB,
	created_at   INTEGER NOT NULL,
	updated_at   INTEGER NOT NULL
);

CREATE TABLE providers (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	kind       TEXT NOT NULL,
	base_url   TEXT NOT NULL DEFAULT '',
	key_sealed BLOB,
	key_hint   TEXT NOT NULL DEFAULT '',
	enabled    INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE notifications (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL,
	title      TEXT NOT NULL,
	body       TEXT NOT NULL,
	item_id    TEXT,
	created_at INTEGER NOT NULL,
	read       INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE uploads (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	mime_type  TEXT NOT NULL,
	size       INTEGER NOT NULL,
	path       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
`,
	`UPDATE secrets SET value_hint = '••••';`,
	`
CREATE VIRTUAL TABLE items_fts USING fts5(body, tokenize='unicode61 remove_diacritics 2', prefix='2 3');
INSERT INTO items_fts(rowid, body) SELECT rowid, CASE WHEN kind = 'files' THEN TRIM(COALESCE(text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(data) THEN data ELSE '{}' END, '$.files') f), '')) WHEN kind != 'tool_call' THEN text WHEN json_valid(data) THEN json_extract(data, '$.title') END FROM items WHERE kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND status != 'streaming';
CREATE TRIGGER items_fts_ai AFTER INSERT ON items WHEN new.kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND new.status != 'streaming' BEGIN
	INSERT INTO items_fts(rowid, body) VALUES (new.rowid, CASE WHEN new.kind = 'files' THEN TRIM(COALESCE(new.text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(new.data) THEN new.data ELSE '{}' END, '$.files') f), '')) WHEN new.kind != 'tool_call' THEN new.text WHEN json_valid(new.data) THEN json_extract(new.data, '$.title') END);
END;
CREATE TRIGGER items_fts_au AFTER UPDATE OF kind, status, text, data ON items
WHEN old.text IS NOT new.text OR old.data IS NOT new.data OR old.status IS NOT new.status OR old.kind IS NOT new.kind BEGIN
	DELETE FROM items_fts WHERE rowid = old.rowid;
	INSERT INTO items_fts(rowid, body) SELECT new.rowid, CASE WHEN new.kind = 'files' THEN TRIM(COALESCE(new.text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(new.data) THEN new.data ELSE '{}' END, '$.files') f), '')) WHEN new.kind != 'tool_call' THEN new.text WHEN json_valid(new.data) THEN json_extract(new.data, '$.title') END WHERE new.kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND new.status != 'streaming';
END;
CREATE TRIGGER items_fts_ad AFTER DELETE ON items BEGIN
	DELETE FROM items_fts WHERE rowid = old.rowid;
END;
ALTER TABLE items ADD COLUMN reactions TEXT;
ALTER TABLE items ADD COLUMN reacted_at INTEGER;
CREATE INDEX items_reacted ON items(thread_id, reacted_at) WHERE reacted_at IS NOT NULL;
`,
	usageMigration,
	`
CREATE TABLE routine_triggers (
	id             TEXT PRIMARY KEY,
	routine_id     TEXT NOT NULL,
	position       INTEGER NOT NULL,
	type           TEXT NOT NULL,
	config         TEXT NOT NULL,
	paused         INTEGER NOT NULL DEFAULT 0,
	state          TEXT NOT NULL DEFAULT '{}',
	key_sealed     BLOB,
	key_hint       TEXT,
	signing_sealed BLOB,
	baseline       TEXT,
	created_at     INTEGER NOT NULL,
	updated_at     INTEGER NOT NULL
);
CREATE INDEX routine_triggers_routine ON routine_triggers(routine_id, position);
INSERT INTO routine_triggers (id, routine_id, position, type, config, state, created_at, updated_at)
	SELECT id || 's', id, 0, 'schedule', json_object('schedule', json(schedule)),
		json_object(
			'nextRunAt', CASE WHEN next_run_at IS NULL THEN NULL ELSE strftime('%Y-%m-%dT%H:%M:%fZ', next_run_at / 1000.0, 'unixepoch') END,
			'lastFiredAt', CASE WHEN last_run_at IS NULL THEN NULL ELSE strftime('%Y-%m-%dT%H:%M:%fZ', last_run_at / 1000.0, 'unixepoch') END),
		created_at, updated_at
	FROM routines WHERE json_valid(schedule) AND json_extract(schedule, '$.type') IS NOT NULL;
ALTER TABLE routine_runs ADD COLUMN trigger_type TEXT NOT NULL DEFAULT 'schedule';
ALTER TABLE routine_runs ADD COLUMN trigger_id TEXT;
ALTER TABLE routine_runs ADD COLUMN detail TEXT;
ALTER TABLE routine_runs ADD COLUMN reason TEXT;
`,
	`
CREATE TABLE groups (
	id               TEXT PRIMARY KEY,
	name             TEXT NOT NULL,
	member_ids       TEXT NOT NULL DEFAULT '[]',
	max_answers      INTEGER NOT NULL DEFAULT 3,
	thread_id        TEXT NOT NULL,
	last_read_seq    INTEGER NOT NULL DEFAULT 0,
	created_at       INTEGER NOT NULL,
	updated_at       INTEGER NOT NULL,
	last_activity_at INTEGER NOT NULL,
	deleted_at       INTEGER
);
CREATE INDEX groups_thread ON groups(thread_id);
ALTER TABLE threads ADD COLUMN group_id TEXT;
`,
	pagesMigration,
	tasksMigration,
	migrationAppleData,
	collectionsMigration,
	trashMigration,
	routineOptionsMigration,
	eventAccountsMigration,
	`ALTER TABLE approval_requests ADD COLUMN details TEXT;`,
	safetyMigration,
	turnsMigration,
	`ALTER TABLE bots ADD COLUMN voice TEXT;`,
	`CREATE INDEX items_client ON items(thread_id, json_extract(data, '$.clientId')) WHERE kind = 'user_message' AND json_valid(data);`,
	instructionsMigration,
	mailAccountsMigration,
	meetingsMigration,
	`ALTER TABLE runtime_sessions ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0;`,
	`ALTER TABLE memories ADD COLUMN said_by TEXT NOT NULL DEFAULT '';
	 ALTER TABLE memories ADD COLUMN over_id TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE mail_senders (
	address  TEXT PRIMARY KEY,
	name     TEXT NOT NULL,
	name_key TEXT NOT NULL,
	first_at INTEGER NOT NULL,
	mails    INTEGER NOT NULL,
	written  INTEGER NOT NULL DEFAULT 0,
	last_key TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;
CREATE INDEX mail_senders_name ON mail_senders(name_key);`,
	chiefMigration,
	`ALTER TABLE memories ADD COLUMN past TEXT NOT NULL DEFAULT '';
DROP TRIGGER memories_ai;
DROP TRIGGER memories_ad;
DROP TRIGGER memories_au;
DROP TABLE memories_fts;
CREATE VIRTUAL TABLE memories_fts USING fts5(content, past, content='memories', content_rowid='rowid', tokenize='porter unicode61');
INSERT INTO memories_fts(memories_fts) VALUES ('rebuild');
CREATE TRIGGER memories_ai AFTER INSERT ON memories BEGIN
	INSERT INTO memories_fts(rowid, content, past) VALUES (new.rowid, new.content, new.past);
END;
CREATE TRIGGER memories_ad AFTER DELETE ON memories BEGIN
	INSERT INTO memories_fts(memories_fts, rowid, content, past) VALUES ('delete', old.rowid, old.content, old.past);
END;
CREATE TRIGGER memories_au AFTER UPDATE OF content, past ON memories BEGIN
	INSERT INTO memories_fts(memories_fts, rowid, content, past) VALUES ('delete', old.rowid, old.content, old.past);
	INSERT INTO memories_fts(rowid, content, past) VALUES (new.rowid, new.content, new.past);
END;`,
	forgottenMigration,
	`ALTER TABLE work_items ADD COLUMN claim TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work_items ADD COLUMN claim_from TEXT NOT NULL DEFAULT '';`,
	everMigration,
	`ALTER TABLE work_items ADD COLUMN claim_state TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE chiefs ADD COLUMN work_list INTEGER NOT NULL DEFAULT 1;`,
	`ALTER TABLE work_items ADD COLUMN changed_by TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE usage_records ADD COLUMN audio_seconds REAL NOT NULL DEFAULT 0;
	 ALTER TABLE usage_records ADD COLUMN characters INTEGER NOT NULL DEFAULT 0;`,
	approvalsMigration,
	`ALTER TABLE bots ADD COLUMN limits TEXT;`,
	classMigration,
	pastMigration,
	sourcesMigration,
	`ALTER TABLE providers ADD COLUMN models TEXT NOT NULL DEFAULT '[]';`,
	`DROP TABLE forgotten;`,
	memoryFilesMigration,
	retireMigration,
	`ALTER TABLE routines ADD COLUMN maker_bot_id TEXT NOT NULL DEFAULT '';`,
}

var searchKinds = []string{"user_message", "assistant_message", "bot_message", "routine_run", "tool_call", "files", "page"}

const forgottenMigration = `
CREATE TABLE forgotten (
	id      TEXT PRIMARY KEY,
	bot_id  TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	words   BLOB NOT NULL,
	items   TEXT NOT NULL,
	turn_id TEXT NOT NULL,
	at      INTEGER NOT NULL
);
CREATE INDEX forgotten_bot ON forgotten(bot_id);
`

const pastMigration = `
UPDATE memories SET past = CASE past WHEN '' THEN '[]' ELSE (
	WITH RECURSIVE lines(n, line, rest) AS (
		SELECT 0, '', past || char(10)
		UNION ALL
		SELECT n + 1, substr(rest, 1, instr(rest, char(10)) - 1), substr(rest, instr(rest, char(10)) + 1) FROM lines WHERE rest <> ''
	), marks AS (
		SELECT n, line, instr(line, ' (says ') AS says, instr(line, ': ') AS colon FROM lines WHERE line <> ''
	), parts AS (
		SELECT n, line, says, colon, substr(line, says + 7) AS said, substr(line, 1, 6) = 'until ' AND colon > 7 AS dated,
			says > 7 AND says < colon AND instr(substr(line, says + 7), '): ') > 0 AS others FROM marks
	)
	SELECT json_group_array(json(CASE
		WHEN dated AND others THEN json_array(substr(line, 7, says - 7), COALESCE(NULLIF(substr(said, 1, instr(said, '): ') - 1), ''), 'somebody'), substr(said, instr(said, '): ') + 3))
		WHEN dated THEN json_array(substr(line, 7, colon - 7), '', substr(line, colon + 2))
		ELSE json_array('', '', line) END) ORDER BY n) FROM parts
) END;
`

const memoryFilesMigration = `
CREATE TABLE memory_files (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT,
	path       TEXT NOT NULL,
	content    TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX memory_files_path ON memory_files(coalesce(bot_id, ''), path);
INSERT INTO memory_files (id, bot_id, path, content, created_at, updated_at)
	SELECT min(id), nullif(bot_id, ''), 'notes.md',
		'# Notes' || char(10) || char(10) || group_concat(line, char(10) ORDER BY created_at, id) || char(10), min(created_at), max(updated_at)
	FROM (SELECT id, bot_id, created_at, updated_at, '- ' || replace(replace(replace(
			trim(content, ' ' || char(9, 10, 13)) || CASE source WHEN 'outside' THEN ' (says ' || coalesce(nullif(said_by, ''), 'somebody') || ', ' ||
				coalesce(date(updated_at / 1000, 'unixepoch'), '1970-01-01') || ')' ELSE '' END,
			char(13, 10), ' '), char(10), ' '), char(13), ' ') AS line
		FROM memories WHERE deleted_at IS NULL)
	GROUP BY coalesce(bot_id, '');
UPDATE approval_rules SET match = json_set(match, '$.tool', 'memory')
	WHERE CASE WHEN json_valid(match) THEN json_extract(match, '$.tool') END IN ('memory_save', 'memory_update', 'memory_*');
DROP TRIGGER IF EXISTS memories_ai;
DROP TRIGGER IF EXISTS memories_ad;
DROP TRIGGER IF EXISTS memories_au;
DROP TABLE IF EXISTS memories_fts;
DROP TABLE memories;
`

const approvalsMigration = `
ALTER TABLE approval_rules ADD COLUMN ends TEXT;
ALTER TABLE approval_rules ADD COLUMN ended_at INTEGER;
CREATE TABLE rule_suggestions (
	id          TEXT PRIMARY KEY,
	bot_id      TEXT NOT NULL,
	offered_at  INTEGER NOT NULL,
	declined_at INTEGER
);
ALTER TABLE devices ADD COLUMN rights TEXT NOT NULL DEFAULT 'all';
ALTER TABLE pairing_codes ADD COLUMN rights TEXT NOT NULL DEFAULT 'all';
`

const pagesMigration = `
CREATE TABLE pages (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL,
	name       TEXT NOT NULL,
	title      TEXT NOT NULL,
	format     TEXT NOT NULL,
	content    TEXT NOT NULL,
	version    INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	updated_by TEXT NOT NULL,
	UNIQUE (bot_id, name)
);
CREATE INDEX pages_updated ON pages(updated_at);
CREATE TABLE page_versions (
	page_id       TEXT NOT NULL,
	version       INTEGER NOT NULL,
	title         TEXT NOT NULL,
	format        TEXT NOT NULL,
	content       TEXT NOT NULL,
	source        TEXT NOT NULL,
	restored_from INTEGER,
	created_at    INTEGER NOT NULL,
	PRIMARY KEY (page_id, version)
);
DROP TRIGGER items_fts_ai;
DROP TRIGGER items_fts_au;
CREATE TRIGGER items_fts_ai AFTER INSERT ON items WHEN new.kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND new.status != 'streaming' BEGIN
	INSERT INTO items_fts(rowid, body) VALUES (new.rowid, CASE WHEN new.kind = 'files' THEN TRIM(COALESCE(new.text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(new.data) THEN new.data ELSE '{}' END, '$.files') f), '')) WHEN new.kind != 'tool_call' THEN new.text WHEN json_valid(new.data) THEN json_extract(new.data, '$.title') END);
END;
CREATE TRIGGER items_fts_au AFTER UPDATE OF kind, status, text, data ON items
WHEN old.text IS NOT new.text OR old.data IS NOT new.data OR old.status IS NOT new.status OR old.kind IS NOT new.kind BEGIN
	DELETE FROM items_fts WHERE rowid = old.rowid;
	INSERT INTO items_fts(rowid, body) SELECT new.rowid, CASE WHEN new.kind = 'files' THEN TRIM(COALESCE(new.text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(new.data) THEN new.data ELSE '{}' END, '$.files') f), '')) WHEN new.kind != 'tool_call' THEN new.text WHEN json_valid(new.data) THEN json_extract(new.data, '$.title') END WHERE new.kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND new.status != 'streaming';
END;
INSERT INTO items_fts(rowid, body) SELECT rowid, CASE WHEN kind = 'files' THEN TRIM(COALESCE(text, '') || ' ' || COALESCE((SELECT group_concat(json_extract(f.value, '$.name'), ' ') FROM json_each(CASE WHEN json_valid(data) THEN data ELSE '{}' END, '$.files') f), '')) WHEN kind != 'tool_call' THEN text WHEN json_valid(data) THEN json_extract(data, '$.title') END FROM items WHERE kind IN ('files', 'page') AND kind IN ('user_message', 'assistant_message', 'bot_message', 'routine_run', 'tool_call', 'files', 'page') AND status != 'streaming';
`

func (s *Store) migrate(ctx context.Context, migrations []string) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if err == sql.ErrNoRows {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if v > len(migrations) {
		return fmt.Errorf("the database was made by a newer Acorn (schema %d, this build knows %d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		err := s.tx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1)
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	return nil
}

func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	return v, err
}
