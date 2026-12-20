package store

// migrations[i] brings the schema from version i to i+1.
var migrations = []string{
	`CREATE TABLE chats (
		jid          TEXT PRIMARY KEY,
		name         TEXT NOT NULL DEFAULT '',
		last_ts      INTEGER NOT NULL DEFAULT 0,
		last_preview TEXT NOT NULL DEFAULT '',
		unread       INTEGER NOT NULL DEFAULT 0,
		pinned       INTEGER NOT NULL DEFAULT 0,
		muted        INTEGER NOT NULL DEFAULT 0,
		archived     INTEGER NOT NULL DEFAULT 0,
		is_group     INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE messages (
		chat_jid    TEXT NOT NULL,
		id          TEXT NOT NULL,
		sender_jid  TEXT NOT NULL DEFAULT '',
		sender_name TEXT NOT NULL DEFAULT '',
		from_me     INTEGER NOT NULL DEFAULT 0,
		ts          INTEGER NOT NULL,
		kind        TEXT NOT NULL,
		text        TEXT NOT NULL DEFAULT '',
		quoted_id   TEXT NOT NULL DEFAULT '',
		forwarded   INTEGER NOT NULL DEFAULT 0,
		edited      INTEGER NOT NULL DEFAULT 0,
		revoked     INTEGER NOT NULL DEFAULT 0,
		status      INTEGER NOT NULL DEFAULT 0,
		extra       TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (chat_jid, id)
	);
	CREATE INDEX messages_chat_ts ON messages (chat_jid, ts);
	CREATE TABLE reactions (
		chat_jid   TEXT NOT NULL,
		msg_id     TEXT NOT NULL,
		sender_jid TEXT NOT NULL,
		emoji      TEXT NOT NULL,
		ts         INTEGER NOT NULL,
		PRIMARY KEY (chat_jid, msg_id, sender_jid)
	);`,
	`ALTER TABLE messages ADD COLUMN media BLOB;`,
	`ALTER TABLE messages ADD COLUMN quoted_sender TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN quoted_text TEXT NOT NULL DEFAULT '';
	ALTER TABLE reactions ADD COLUMN from_me INTEGER NOT NULL DEFAULT 0;`,
	`CREATE TABLE poll_votes (
		chat_jid TEXT NOT NULL,
		poll_id  TEXT NOT NULL,
		voter    TEXT NOT NULL,
		options  TEXT NOT NULL,
		from_me  INTEGER NOT NULL DEFAULT 0,
		ts       INTEGER NOT NULL,
		PRIMARY KEY (chat_jid, poll_id, voter)
	);`,
	// placeholders for bookkeeping messages (pins, keep-in-chat...) that are
	// now skipped instead of shown
	`DELETE FROM messages WHERE kind = 'unsupported' AND text = '[message]';`,
}
