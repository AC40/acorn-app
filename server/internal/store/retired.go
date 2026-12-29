package store

const chiefMigration = `
CREATE TABLE chiefs (
	bot_id     TEXT PRIMARY KEY REFERENCES bots(id) ON DELETE CASCADE,
	is_on      INTEGER NOT NULL,
	brief_at   TEXT NOT NULL,
	budget     INTEGER NOT NULL,
	quiet_from TEXT NOT NULL,
	quiet_to   TEXT NOT NULL
) WITHOUT ROWID;
CREATE TABLE work_items (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	what       TEXT NOT NULL,
	who        TEXT NOT NULL,
	owner      TEXT NOT NULL,
	due_at     INTEGER,
	day_only   INTEGER NOT NULL,
	note       TEXT NOT NULL,
	source     TEXT NOT NULL,
	state      TEXT NOT NULL,
	closed     TEXT NOT NULL,
	closed_at  INTEGER,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX work_items_bot ON work_items(bot_id, state, due_at);
CREATE TABLE told (
	id       TEXT PRIMARY KEY,
	bot_id   TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	title    TEXT NOT NULL,
	text     TEXT NOT NULL,
	why_now  TEXT NOT NULL,
	work_id  TEXT NOT NULL,
	act_by   INTEGER,
	state    TEXT NOT NULL,
	reason   TEXT NOT NULL,
	reminder INTEGER NOT NULL,
	feedback TEXT NOT NULL DEFAULT '',
	item_id  TEXT NOT NULL,
	at       INTEGER NOT NULL
);
CREATE INDEX told_bot ON told(bot_id, at);
CREATE TABLE lessons (
	id         TEXT PRIMARY KEY,
	bot_id     TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
	kind       TEXT NOT NULL,
	text       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX lessons_bot ON lessons(bot_id, created_at);
`

const retireMigration = `
DELETE FROM apple_grants WHERE kind = 'mail';
DELETE FROM settings WHERE key IN ('meetings_cal', 'meetings_cal_seen');
DROP TABLE event_accounts;
UPDATE pages SET updated_by = 'bot' WHERE updated_by = 'data';
UPDATE routine_triggers SET paused = 1, signing_sealed = NULL,
	state = json_set(state, '$.nextRunAt', NULL, '$.pausedReason', 'Paused: Acorn no longer watches GitHub and Linear itself. Use a schedule on which the bot looks, or a webhook trigger, in its place.')
WHERE type = 'event' AND json_extract(config, '$.event.source') IN ('github', 'linear');

UPDATE routines SET created_by = 'user', prompt = 'Write my morning brief. Look at my calendar for today, at your memory, and at the mail since the last brief, also at the mail I sent. First: what is open and due in the next three days, of what I promised and of what others promised me. Then the dates of today with time and place, and what changed. Then what is new and matters. Leave out advertising and what I know already. Keep it short.'
WHERE created_by = 'chief' AND name = 'Morning brief' AND bot_id IN (SELECT bot_id FROM chiefs WHERE is_on);
UPDATE routines SET created_by = 'user', notify = 'on_findings', prompt = 'New mail has arrived. Read it, and update your memory with facts that are new or have changed and with promises that were made, kept or dropped. Then decide whether I must know it now: something today changes, somebody waits for me now, or money or a deadline is lost today. If yes, tell me in one or two sentences what happened and what I have to do until when. Between ' ||
	(SELECT quiet_from || ' and ' || quiet_to FROM chiefs WHERE chiefs.bot_id = routines.bot_id) || ' tell me only what cannot wait for the morning. If I do not have to know it now, there is nothing to report.'
WHERE created_by = 'chief' AND name = 'New mail' AND bot_id IN (SELECT bot_id FROM chiefs WHERE is_on);
DELETE FROM routine_runs WHERE routine_id IN (SELECT id FROM routines WHERE created_by = 'chief');
DELETE FROM routine_triggers WHERE routine_id IN (SELECT id FROM routines WHERE created_by = 'chief');
DELETE FROM routine_reports WHERE routine_id IN (SELECT id FROM routines WHERE created_by = 'chief');
DELETE FROM routines WHERE created_by = 'chief';
`
