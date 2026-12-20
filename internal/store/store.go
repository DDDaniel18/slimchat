// Package store keeps chats and messages in SQLite (pure-Go modernc driver).
// The same *sql.DB also hosts whatsmeow's device store.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"slimchat/internal/model"

	_ "modernc.org/sqlite"
)

type Store struct{ db *sql.DB }

// Open opens (or creates) the database at path and runs migrations.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+
		"?_txlock=immediate&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) DB() *sql.DB  { return s.db }
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (v INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(v), 0) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	for ; v < len(migrations); v++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_version (v) VALUES (?)`, v+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// UpsertMessage inserts m, or on a duplicate (chat, id) refreshes its content
// while keeping the higher status. inserted reports whether the row is new.
func (s *Store) UpsertMessage(m model.Message) (inserted bool, err error) {
	res, err := s.db.Exec(`INSERT INTO messages
		(chat_jid, id, sender_jid, sender_name, from_me, ts, kind, text, quoted_id, forwarded, edited, revoked, status, extra, media, quoted_sender, quoted_text)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT (chat_jid, id) DO NOTHING`,
		m.ChatJID, m.ID, m.SenderJID, m.SenderName, m.FromMe, m.TS, m.Kind, m.Text,
		m.QuotedID, m.Forwarded, m.Edited, m.Revoked, m.Status, m.Extra, m.Media, m.QuotedSender, m.QuotedText)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return true, nil
	}
	return false, s.SetStatus(m.ChatJID, m.ID, m.Status)
}

func (s *Store) UpsertChat(c model.Chat) error {
	_, err := s.db.Exec(`INSERT INTO chats (jid, name, last_ts, last_preview, unread, pinned, muted, archived, is_group)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT (jid) DO UPDATE SET name=excluded.name, last_ts=excluded.last_ts,
			last_preview=excluded.last_preview, unread=excluded.unread, pinned=excluded.pinned,
			muted=excluded.muted, archived=excluded.archived, is_group=excluded.is_group`,
		c.JID, c.Name, c.LastTS, c.LastPreview, c.Unread, c.Pinned, muteValue(c.Muted), c.Archived, c.IsGroup)
	return err
}

// BumpChat records activity in a chat, creating it if missing. An older ts
// leaves the last-message fields alone; incUnread adds one unread either way.
func (s *Store) BumpChat(jid string, ts int64, preview string, incUnread bool) error {
	inc := 0
	if incUnread {
		inc = 1
	}
	_, err := s.db.Exec(`INSERT INTO chats (jid, last_ts, last_preview, unread) VALUES (?,?,?,?)
		ON CONFLICT (jid) DO UPDATE SET
			last_preview = CASE WHEN excluded.last_ts >= chats.last_ts THEN excluded.last_preview ELSE chats.last_preview END,
			last_ts      = MAX(chats.last_ts, excluded.last_ts),
			unread       = chats.unread + ?`,
		jid, ts, preview, inc, inc)
	return err
}

func (s *Store) ListChats(limit int) ([]model.Chat, error) {
	rows, err := s.db.Query(`SELECT jid, name, last_ts, last_preview, unread, pinned, (muted = -1 OR muted > CAST(strftime('%s','now') AS INTEGER)), archived, is_group
		FROM chats ORDER BY pinned DESC, last_ts DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Chat
	for rows.Next() {
		var c model.Chat
		if err := rows.Scan(&c.JID, &c.Name, &c.LastTS, &c.LastPreview, &c.Unread,
			&c.Pinned, &c.Muted, &c.Archived, &c.IsGroup); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MessagesBefore returns up to limit messages older than the message
// (beforeTS, beforeID), oldest first. beforeTS 0 means the latest page. The ID
// breaks ties between messages sent in the same second.
// SearchMessages finds messages whose text contains q (case insensitive for
// Latin letters), newest first: in one chat, or in all chats when chatJID is
// empty.
func (s *Store) SearchMessages(chatJID, q string, limit int) ([]model.Message, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, nil
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)
	rows, err := s.db.Query(`SELECT chat_jid, id, sender_jid, sender_name, from_me, ts, kind, text
		FROM messages WHERE (? = '' OR chat_jid = ?) AND revoked = 0 AND kind != 'unsupported' AND text LIKE ? ESCAPE '\'
		ORDER BY ts DESC, rowid DESC LIMIT ?`, chatJID, chatJID, "%"+esc+"%", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var m model.Message
		if err := rows.Scan(&m.ChatJID, &m.ID, &m.SenderJID, &m.SenderName, &m.FromMe, &m.TS, &m.Kind, &m.Text); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) MessagesBefore(chatJID string, beforeTS int64, beforeID string, limit int) ([]model.Message, error) {
	if beforeTS == 0 {
		beforeTS = 1<<63 - 1
	}
	rows, err := s.db.Query(`SELECT chat_jid, id, sender_jid, sender_name, from_me, ts, kind, text,
			quoted_id, forwarded, edited, revoked, status, extra, quoted_sender, quoted_text
		FROM messages WHERE chat_jid = ? AND (ts < ? OR (ts = ? AND rowid < COALESCE(
			(SELECT rowid FROM messages WHERE chat_jid = ? AND id = ?), -1)))
		ORDER BY ts DESC, rowid DESC LIMIT ?`,
		chatJID, beforeTS, beforeTS, chatJID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var m model.Message
		if err := rows.Scan(&m.ChatJID, &m.ID, &m.SenderJID, &m.SenderName, &m.FromMe, &m.TS, &m.Kind,
			&m.Text, &m.QuotedID, &m.Forwarded, &m.Edited, &m.Revoked, &m.Status, &m.Extra,
			&m.QuotedSender, &m.QuotedText); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := s.attachReactions(chatJID, out); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Kind == "poll" {
			if out[i].Votes, err = s.votes(chatJID, out[i].ID); err != nil {
				return nil, err
			}
		}
	}
	return out, rows.Err()
}

// SetStatus raises a message's status; it never lowers it.
func (s *Store) SetStatus(chatJID, id string, status int) error {
	_, err := s.db.Exec(`UPDATE messages SET status = MAX(status, ?) WHERE chat_jid = ? AND id = ?`,
		status, chatJID, id)
	return err
}

func (s *Store) MarkChatRead(jid string) error {
	_, err := s.db.Exec(`UPDATE chats SET unread = 0 WHERE jid = ?`, jid)
	return err
}

// Chat returns one chat; sql.ErrNoRows if it does not exist.
func (s *Store) Chat(jid string) (model.Chat, error) {
	var c model.Chat
	err := s.db.QueryRow(`SELECT jid, name, last_ts, last_preview, unread, pinned, (muted = -1 OR muted > CAST(strftime('%s','now') AS INTEGER)), archived, is_group
		FROM chats WHERE jid = ?`, jid).Scan(&c.JID, &c.Name, &c.LastTS, &c.LastPreview, &c.Unread,
		&c.Pinned, &c.Muted, &c.Archived, &c.IsGroup)
	return c, err
}

// SetChatMeta sets the display name (an empty name keeps the old one) and the
// group flag, creating the chat if it is missing.
func (s *Store) SetChatMeta(jid, name string, isGroup bool) error {
	_, err := s.db.Exec(`INSERT INTO chats (jid, name, is_group) VALUES (?,?,?)
		ON CONFLICT (jid) DO UPDATE SET
			name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE chats.name END,
			is_group = excluded.is_group`, jid, name, isGroup)
	return err
}

func (s *Store) SetUnread(jid string, n int) error {
	_, err := s.db.Exec(`UPDATE chats SET unread = ? WHERE jid = ?`, n, jid)
	return err
}

// Message returns one message; sql.ErrNoRows if it does not exist.
func (s *Store) Message(chatJID, id string) (model.Message, error) {
	var m model.Message
	err := s.db.QueryRow(`SELECT chat_jid, id, sender_jid, sender_name, from_me, ts, kind, text,
			quoted_id, forwarded, edited, revoked, status, extra, quoted_sender, quoted_text
		FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&m.ChatJID, &m.ID, &m.SenderJID,
		&m.SenderName, &m.FromMe, &m.TS, &m.Kind, &m.Text, &m.QuotedID, &m.Forwarded, &m.Edited,
		&m.Revoked, &m.Status, &m.Extra, &m.QuotedSender, &m.QuotedText)
	if err != nil {
		return m, err
	}
	if m.Reactions, err = s.reactions(chatJID, id); err != nil {
		return m, err
	}
	if m.Kind == "poll" {
		m.Votes, err = s.votes(chatJID, id)
	}
	return m, err
}

// MarkFailed flags one of my messages as not sent, if it is still pending.
func (s *Store) MarkFailed(chatJID, id string) error {
	_, err := s.db.Exec(`UPDATE messages SET status = -1 WHERE chat_jid = ? AND id = ? AND status = 0`, chatJID, id)
	return err
}

// FailPending flags every still-pending message as failed. Run at startup:
// anything pending then was cut off by a quit or crash mid-send.
func (s *Store) FailPending() (int64, error) {
	res, err := s.db.Exec(`UPDATE messages SET status = -1 WHERE from_me = 1 AND status = 0`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetArchived sets a chat's archived flag (from the phone); unknown chats are ignored.
func (s *Store) SetArchived(jid string, archived bool) error {
	_, err := s.db.Exec(`UPDATE chats SET archived = ? WHERE jid = ?`, archived, jid)
	return err
}

// The muted column holds when the mute ends (unix seconds), -1 for forever,
// 0 for not muted; Chat.Muted is computed from it at read time.
func muteValue(muted bool) int64 {
	if muted {
		return -1
	}
	return 0
}

// SetMuted sets until when a chat is muted: -1 forever, 0 not muted.
func (s *Store) SetMuted(jid string, until int64) error {
	_, err := s.db.Exec(`UPDATE chats SET muted = ? WHERE jid = ?`, until, jid)
	return err
}

// SetPinned sets a chat's pinned flag (from the phone).
func (s *Store) SetPinned(jid string, pinned bool) error {
	_, err := s.db.Exec(`UPDATE chats SET pinned = ? WHERE jid = ?`, pinned, jid)
	return err
}

// DeleteChat removes a chat with its messages and reactions.
func (s *Store) DeleteChat(jid string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM reactions WHERE chat_jid = ?`,
		`DELETE FROM messages WHERE chat_jid = ?`,
		`DELETE FROM chats WHERE jid = ?`,
	} {
		if _, err := tx.Exec(q, jid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MediaBlob returns a message's stored media sub-message (protobuf).
func (s *Store) MediaBlob(chatJID, id string) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(`SELECT media FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&b)
	return b, err
}

// SetReaction records sender's reaction to a message; emoji "" removes it.
func (s *Store) SetReaction(chatJID, msgID, sender, emoji string, fromMe bool, ts int64) error {
	if emoji == "" {
		_, err := s.db.Exec(`DELETE FROM reactions WHERE chat_jid = ? AND msg_id = ? AND sender_jid = ?`, chatJID, msgID, sender)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO reactions (chat_jid, msg_id, sender_jid, emoji, ts, from_me) VALUES (?,?,?,?,?,?)
		ON CONFLICT (chat_jid, msg_id, sender_jid) DO UPDATE SET emoji = excluded.emoji, ts = excluded.ts, from_me = excluded.from_me`,
		chatJID, msgID, sender, emoji, ts, fromMe)
	return err
}

func (s *Store) reactions(chatJID, msgID string) ([]model.Reaction, error) {
	rows, err := s.db.Query(`SELECT sender_jid, emoji, from_me FROM reactions WHERE chat_jid = ? AND msg_id = ? ORDER BY ts`, chatJID, msgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Reaction
	for rows.Next() {
		var r model.Reaction
		if err := rows.Scan(&r.Sender, &r.Emoji, &r.FromMe); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// attachReactions fills Reactions for a page of messages with one query.
func (s *Store) attachReactions(chatJID string, msgs []model.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	idx := make(map[string]int, len(msgs))
	for i, m := range msgs {
		idx[m.ID] = i
	}
	rows, err := s.db.Query(`SELECT msg_id, sender_jid, emoji, from_me FROM reactions
		WHERE chat_jid = ? AND msg_id IN (SELECT id FROM messages WHERE chat_jid = ? AND ts >= ? AND ts <= ?) ORDER BY ts`,
		chatJID, chatJID, msgs[0].TS, msgs[len(msgs)-1].TS)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r model.Reaction
		if err := rows.Scan(&id, &r.Sender, &r.Emoji, &r.FromMe); err != nil {
			return err
		}
		if i, ok := idx[id]; ok {
			msgs[i].Reactions = append(msgs[i].Reactions, r)
		}
	}
	return rows.Err()
}

// EditMessage replaces a message's text and flags it edited.
func (s *Store) EditMessage(chatJID, id, text string) error {
	_, err := s.db.Exec(`UPDATE messages SET text = ?, edited = 1 WHERE chat_jid = ? AND id = ? AND revoked = 0`, text, chatJID, id)
	return err
}

// RevokeMessage marks a message deleted for everyone and drops its content.
// DeleteMessage removes a message and its reactions and votes.
func (s *Store) DeleteMessage(chatJID, id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM messages WHERE chat_jid = ? AND id = ?`,
		`DELETE FROM reactions WHERE chat_jid = ? AND msg_id = ?`,
		`DELETE FROM poll_votes WHERE chat_jid = ? AND poll_id = ?`,
	} {
		if _, err := tx.Exec(q, chatJID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) RevokeMessage(chatJID, id string) error {
	_, err := s.db.Exec(`UPDATE messages SET revoked = 1, text = '', extra = '', media = NULL WHERE chat_jid = ? AND id = ?`, chatJID, id)
	return err
}

// SetPreview sets a chat's one-line preview without touching time or unread.
func (s *Store) SetPreview(jid, preview string) error {
	_, err := s.db.Exec(`UPDATE chats SET last_preview = ? WHERE jid = ?`, preview, jid)
	return err
}

// SetVote records a voter's current choice in a poll (replacing earlier ones).
func (s *Store) SetVote(chatJID, pollID, voter string, options []string, fromMe bool, ts int64) error {
	b, err := json.Marshal(options)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO poll_votes (chat_jid, poll_id, voter, options, from_me, ts) VALUES (?,?,?,?,?,?)
		ON CONFLICT (chat_jid, poll_id, voter) DO UPDATE SET options = excluded.options, ts = excluded.ts`,
		chatJID, pollID, voter, string(b), fromMe, ts)
	return err
}

func (s *Store) votes(chatJID, pollID string) ([]model.Vote, error) {
	rows, err := s.db.Query(`SELECT voter, options, from_me FROM poll_votes WHERE chat_jid = ? AND poll_id = ? ORDER BY ts`, chatJID, pollID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Vote
	for rows.Next() {
		var v model.Vote
		var opts string
		if err := rows.Scan(&v.Voter, &opts, &v.FromMe); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(opts), &v.Options)
		out = append(out, v)
	}
	return out, rows.Err()
}

// SetMedia replaces a message's stored media sub-message.
func (s *Store) SetMedia(chatJID, id string, blob []byte) error {
	_, err := s.db.Exec(`UPDATE messages SET media = ? WHERE chat_jid = ? AND id = ?`, blob, chatJID, id)
	return err
}
