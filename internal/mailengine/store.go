package mailengine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

const (
	LocalCalendarID      = "local-default"
	LocalAddressBookID   = "local-ab"
	LocalAddressBookName = "MailCove Kontakte"
)

// Store wraps the local SQLite database (+ FTS5) for instant reads, search,
// offline access, local calendars, contacts, and filter rules.
// Writes are serialized through db (MaxOpenConns(1)); concurrent reads use rdb
// (MaxOpenConns(4), read-only WAL connections) so UI queries never stall behind sync writes.
type Store struct {
	db   *sql.DB
	rdb  *sql.DB
	path string
	// remindMu guards the read-modify-write of the reminded-events set (background.go).
	remindMu sync.Mutex
	// blockMu guards the read-modify-write of the blocked-senders rules (mute.go).
	blockMu sync.Mutex
	// renamed maps the ID of a moved mail to its new one (action_queue.go).
	renamed sync.Map
	leaseID string // this process, for claimActions
}

// readDB returns the read-only WAL connection pool (or db for in-memory/URI stores).
func (s *Store) readDB() *sql.DB {
	if s.rdb != nil {
		return s.rdb
	}
	return s.db
}

// StoredFolder represents a cached IMAP folder.
type StoredFolder struct {
	ID          string
	AccountID   string
	Name        string
	Path        string
	Delimiter   string
	Type        string
	SpecialUse  []string
	UIDValidity uint32
	UIDNext     uint32
	LastSync    string
	UnreadCount int
}

// StoredMessage represents a cached email header + optional fetched body.
type StoredMessage struct {
	ID          string
	AccountID   string
	FolderID    string
	FolderPath  string
	UID         uint32
	MessageID   string
	ThreadID    string
	InReplyTo   string
	References  string
	Subject     string
	From        string
	To          []string
	CC          []string
	DateISO     string
	DateUnix    int64
	Read        bool
	Flagged     bool
	Size        int64
	BodyText    string
	BodyHTML    string
	BodyFetched bool
	Attachments []backend.Attachment
	Headers     map[string]string
	RawEML      []byte
	// AuthResults is trustedAuthResults of a mail whose original was dropped.
	AuthResults  string
	HasICS       bool
	ICSBody      string
	SnoozedUntil int64
	// Snippet is the list's preview line, made when the body is fetched; "" for encrypted mails
	// (it is never made from decrypted content) and for mails whose body was not fetched.
	Snippet string
}

// SubscriptionSummary aliases backend.SubscriptionSummary for mailengine callers.
type SubscriptionSummary = backend.SubscriptionSummary

// StoredCalendar represents a local, Google, or iCal calendar.
type StoredCalendar struct {
	ID         string
	Name       string
	Source     string // "local", "google", "microsoft", "caldav", "ical"
	ReadOnly   bool
	Color      string
	SyncToken  string
	ETag       string
	ExternalID string
	LastSync   string
}

// StoredEvent represents a calendar event (single or recurring master).
type StoredEvent struct {
	ID           string
	CalendarID   string
	CalendarName string
	ExternalID   string
	UID          string
	Title        string
	StartISO     string
	EndISO       string
	StartUnix    int64
	EndUnix      int64
	AllDay       bool
	Location     string
	Description  string
	RRule        string
	ExDates      []string
	RecurrenceID string
	IsRecurring  bool
	ReadOnly     bool
	ETag         string
	RawICS       string
	Status       string
	SelfResponse string
	// ReminderMin is the alarm before the start: 0 the app's default, ReminderNone none, else
	// minutes (VALARM on CalDAV, the column alone for local calendars).
	ReminderMin int
	// Organizer ("Name <email>") and Attendees of an invitation; Sequence counts the versions
	// sent to the attendees (RFC 5546).
	Organizer string
	Attendees []backend.EventAttendee
	Sequence  int
	// Href is the CalDAV resource path/URL as reported by the server (may differ from UID).
	Href string
	// RecurringEventID is the master event's external ID for Google Calendar exception instances.
	RecurringEventID string
	// StartTZ / EndTZ hold the IANA timezone IDs (e.g. "Europe/Berlin") for DST-safe recurrence
	// expansion and CalDAV/Google writeback.
	StartTZ string
	EndTZ   string
	// Recurrence stores the full provider recurrence list (e.g. Google RRULE + EXDATE + RDATE)
	// so PATCH writes do not drop EXDATE/RDATE entries.
	Recurrence []string
}

// ContactDAVMeta holds CardDAV identity and optimistic-concurrency metadata for a stored contact.
type ContactDAVMeta struct {
	UID        string
	Href       string
	ETag       string
	RawVCard   string
	LocalDirty bool
}

// StoredFilter represents a local OmaThunder rule executed directly on IMAP messages.
type StoredFilter struct {
	ID         string
	AccountID  string
	Name       string
	Enabled    bool
	MatchAll   bool
	Conditions []triage.NativeCondition
	Actions    []backend.FilterActionSpec
	Position   int
}

// sqliteReadMaxOpenConns bounds the concurrent read-only WAL connection pool.
const sqliteReadMaxOpenConns = 4

// sqliteReadDSNForSlash builds a read-only SQLite file URI from a slash-separated absolute path.
// It returns ok=false for UNC or extended-length Windows paths (starting with "//"), where SQLite
// file URIs are ambiguous or rejected and a single-pool fallback is safer.
func sqliteReadDSNForSlash(slash string) (dsn string, ok bool) {
	if strings.HasPrefix(slash, "//") {
		return "", false
	}
	if !strings.HasPrefix(slash, "/") {
		// Windows drive paths (e.g. "C:/Users/...") require a leading slash in file:// URIs.
		slash = "/" + slash
	}
	q := url.Values{}
	q.Add("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: q.Encode(),
	}
	return u.String(), true
}

// sqliteReadDSN builds a read-only SQLite file URI with per-connection pragmas
// for modernc.org/sqlite so every pooled connection gets query_only and busy_timeout.
func sqliteReadDSN(path string) (string, bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", false, err
	}
	dsn, ok := sqliteReadDSNForSlash(filepath.ToSlash(abs))
	return dsn, ok, nil
}

// OpenStore opens (or creates) the SQLite database at path and initializes the schema.
func OpenStore(path string) (*Store, error) {
	return openStore(path, storeBusyTimeout)
}

// storeBusyTimeout is how long a write waits for another process.
const storeBusyTimeout = 5 * time.Second

// walSizeLimit is what a checkpoint leaves of the WAL file. Without it the file keeps the size of
// its largest transaction, which after shrinking the database is the whole database.
const walSizeLimit = 64 << 20

func openStore(path string, busy time.Duration) (*Store, error) {
	if path == "" {
		// The driver takes a DSN that starts with "?" as a file name.
		path = ":memory:"
	}
	isFile := path != ":memory:" && !strings.HasPrefix(path, "file:")
	if isFile {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	// In the DSN, as they belong to a connection, and database/sql opens a new one when a deadline
	// interrupted a write.
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	db, err := sql.Open("sqlite", path+sep+fmt.Sprintf("_pragma=busy_timeout(%d)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=journal_size_limit(%d)", busy.Milliseconds(), walSizeLimit))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single writer pool eliminates SQLITE_BUSY under concurrent IDLE/sync/UI traffic.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	pragmas := []string{
		// Another process (the app or its MCP server) may be rebuilding the search index just now,
		// which takes seconds on a large mailbox. First, as the others need the database, too.
		fmt.Sprintf(`PRAGMA busy_timeout=%d;`, migrateBusyTimeout.Milliseconds()),
		`PRAGMA journal_mode=WAL;`,
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite pragma %s: %w", p, err)
		}
	}
	st := &Store{db: db, rdb: db, path: path}
	if err := st.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA busy_timeout=%d;`, busy.Milliseconds())); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("sqlite busy timeout: %w", err)
	}
	if isFile {
		dsn, ok, err := sqliteReadDSN(path)
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite read dsn: %w", err)
		}
		if ok {
			rdb, err := sql.Open("sqlite", dsn)
			if err != nil {
				_ = db.Close()
				return nil, fmt.Errorf("open sqlite read pool: %w", err)
			}
			rdb.SetMaxOpenConns(sqliteReadMaxOpenConns)
			rdb.SetMaxIdleConns(sqliteReadMaxOpenConns)
			if err := rdb.Ping(); err != nil {
				_ = rdb.Close()
				_ = db.Close()
				return nil, fmt.Errorf("ping sqlite read pool: %w", err)
			}
			st.rdb = rdb
		}
	}
	return st, nil
}

// migrateBusyTimeout is how long opening the database waits for another process's migration.
const migrateBusyTimeout = 2 * time.Minute

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var firstErr error
	if s.rdb != nil && s.rdb != s.db {
		if err := s.rdb.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS folders (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			name TEXT NOT NULL,
			path TEXT NOT NULL,
			delimiter TEXT NOT NULL DEFAULT '/',
			type TEXT NOT NULL DEFAULT '',
			special_use_json TEXT NOT NULL DEFAULT '[]',
			uid_validity INTEGER NOT NULL DEFAULT 0,
			uid_next INTEGER NOT NULL DEFAULT 0,
			last_sync TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_folders_account ON folders(account_id);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_folders_acc_path ON folders(account_id, path);`,

		`CREATE TABLE IF NOT EXISTS messages (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			folder_id TEXT NOT NULL,
			folder_path TEXT NOT NULL,
			uid INTEGER NOT NULL,
			message_id TEXT NOT NULL DEFAULT '',
			thread_id TEXT NOT NULL DEFAULT '',
			in_reply_to TEXT NOT NULL DEFAULT '',
			references_hdr TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			from_addr TEXT NOT NULL DEFAULT '',
			to_json TEXT NOT NULL DEFAULT '[]',
			cc_json TEXT NOT NULL DEFAULT '[]',
			date_iso TEXT NOT NULL DEFAULT '',
			date_unix INTEGER NOT NULL DEFAULT 0,
			read INTEGER NOT NULL DEFAULT 0,
			flagged INTEGER NOT NULL DEFAULT 0,
			tags_json TEXT NOT NULL DEFAULT '[]', -- unused (local tags were never shown); kept to avoid a destructive migration
			size INTEGER NOT NULL DEFAULT 0,
			body_text TEXT NOT NULL DEFAULT '',
			body_html TEXT NOT NULL DEFAULT '',
			body_fetched INTEGER NOT NULL DEFAULT 0,
			attachments_json TEXT NOT NULL DEFAULT '[]',
			headers_json TEXT NOT NULL DEFAULT '{}',
			raw_eml BLOB,
			has_ics INTEGER NOT NULL DEFAULT 0,
			ics_body TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_acc_folder_uid ON messages(account_id, folder_id, uid);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_folder_read ON messages(folder_id, read);`,
		// A folder page (WHERE folder_id = ? ORDER BY date_unix DESC LIMIT n) walks this index
		// instead of sorting the whole folder or account.
		`CREATE INDEX IF NOT EXISTS idx_messages_folder_date ON messages(folder_id, date_unix DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_date ON messages(date_unix DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_unread ON messages(account_id, read, date_unix DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_thread ON messages(thread_id);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_thread_date ON messages(thread_id, date_unix);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_msgid ON messages(message_id);`,
		`CREATE INDEX IF NOT EXISTS idx_messages_inreplyto ON messages(in_reply_to);`,

		createFTS,

		`CREATE TABLE IF NOT EXISTS calendars (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT 'local',
			read_only INTEGER NOT NULL DEFAULT 0,
			color TEXT NOT NULL DEFAULT '#7aa2f7',
			sync_token TEXT NOT NULL DEFAULT '',
			etag TEXT NOT NULL DEFAULT '',
			external_id TEXT NOT NULL DEFAULT '',
			last_sync TEXT NOT NULL DEFAULT ''
		);`,

		`CREATE TABLE IF NOT EXISTS calendar_events (
			id TEXT PRIMARY KEY,
			calendar_id TEXT NOT NULL,
			external_id TEXT NOT NULL DEFAULT '',
			uid TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			start_iso TEXT NOT NULL DEFAULT '',
			end_iso TEXT NOT NULL DEFAULT '',
			start_unix INTEGER NOT NULL DEFAULT 0,
			end_unix INTEGER NOT NULL DEFAULT 0,
			all_day INTEGER NOT NULL DEFAULT 0,
			location TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			rrule TEXT NOT NULL DEFAULT '',
			exdates_json TEXT NOT NULL DEFAULT '[]',
			recurrence_id TEXT NOT NULL DEFAULT '',
			is_recurring INTEGER NOT NULL DEFAULT 0,
			read_only INTEGER NOT NULL DEFAULT 0,
			etag TEXT NOT NULL DEFAULT '',
			raw_ics TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'confirmed'
		);`,
		`CREATE INDEX IF NOT EXISTS idx_events_cal_range ON calendar_events(calendar_id, start_unix, end_unix);`,
		`CREATE INDEX IF NOT EXISTS idx_events_ext ON calendar_events(calendar_id, external_id);`,
		`CREATE INDEX IF NOT EXISTS idx_events_uid ON calendar_events(lower(uid));`,

		`CREATE TABLE IF NOT EXISTS contacts (
			id TEXT PRIMARY KEY,
			address_book_id TEXT NOT NULL DEFAULT 'local-ab',
			display_name TEXT NOT NULL DEFAULT '',
			first_name TEXT NOT NULL DEFAULT '',
			last_name TEXT NOT NULL DEFAULT '',
			email TEXT NOT NULL DEFAULT '',
			second_email TEXT NOT NULL DEFAULT '',
			phone TEXT NOT NULL DEFAULT '',
			mobile TEXT NOT NULL DEFAULT '',
			company TEXT NOT NULL DEFAULT '',
			job_title TEXT NOT NULL DEFAULT '',
			website TEXT NOT NULL DEFAULT '',
			address TEXT NOT NULL DEFAULT '',
			notes TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_email ON contacts(lower(email));`,

		`CREATE TABLE IF NOT EXISTS filters (
			id TEXT PRIMARY KEY,
			account_id TEXT NOT NULL,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			match_all INTEGER NOT NULL DEFAULT 0,
			conditions_json TEXT NOT NULL DEFAULT '[]',
			actions_json TEXT NOT NULL DEFAULT '[]',
			position INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_filters_acc_name ON filters(account_id, lower(name));`,

		`CREATE TABLE IF NOT EXISTS muted_threads (
			thread_id TEXT PRIMARY KEY,
			muted_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS idempotency_keys (
			key TEXT PRIMARY KEY,
			result_json TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);`,

		`CREATE TABLE IF NOT EXISTS kv_meta (
			k TEXT PRIMARY KEY,
			v TEXT NOT NULL
		);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate sqlite: %w", err)
		}
	}
	// Idempotent column addition for existing databases.
	if _, err := s.db.Exec(`ALTER TABLE calendar_events ADD COLUMN self_response TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("migrate calendar_events.self_response: %w", err)
		}
	} else {
		// Newly added column on an existing DB: trigger one full Google Calendar sync to backfill self_response.
		_, _ = s.db.Exec(`UPDATE calendars SET sync_token = '' WHERE source = 'google'`)
	}
	// The mail list's preview line, added in 0.7.22; filled for already fetched bodies once.
	if _, err := s.db.Exec(`ALTER TABLE messages ADD COLUMN snippet TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("migrate messages.snippet: %w", err)
		}
	} else if err := s.backfillSnippets(); err != nil {
		return fmt.Errorf("backfill messages.snippet: %w", err)
	}
	// Per-event reminder (0 = the app's default), added in 0.7.22.
	if _, err := s.db.Exec(`ALTER TABLE calendar_events ADD COLUMN reminder_min INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("migrate calendar_events.reminder_min: %w", err)
		}
	}
	// Organizer and attendees of events, added in 0.7.46: Google calendars sync once more to
	// fill them.
	for _, col := range []string{
		`organizer TEXT NOT NULL DEFAULT ''`,
		`attendees_json TEXT NOT NULL DEFAULT ''`,
		`sequence INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := s.db.Exec(`ALTER TABLE calendar_events ADD COLUMN ` + col); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("migrate calendar_events %s: %w", col, err)
			}
		} else if strings.HasPrefix(col, "attendees_json") {
			_, _ = s.db.Exec(`UPDATE calendars SET sync_token = '' WHERE source = 'google'`)
		}
	}
	// CalDAV resource href, Google recurring exception linkage, timezones, and full recurrence list.
	for _, col := range []string{
		`href TEXT NOT NULL DEFAULT ''`,
		`recurring_event_id TEXT NOT NULL DEFAULT ''`,
		`start_tz TEXT NOT NULL DEFAULT ''`,
		`end_tz TEXT NOT NULL DEFAULT ''`,
		`recurrence_json TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := s.db.Exec(`ALTER TABLE calendar_events ADD COLUMN ` + col); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("migrate calendar_events %s: %w", col, err)
			}
		} else if strings.HasPrefix(col, "recurring_event_id") {
			_, _ = s.db.Exec(`UPDATE calendars SET sync_token = '' WHERE source = 'google'`)
		}
	}
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS idx_events_cal_href ON calendar_events(calendar_id, href)`,
		`CREATE INDEX IF NOT EXISTS idx_events_cal_recid ON calendar_events(calendar_id, recurring_event_id)`,
	} {
		if _, err := s.db.Exec(idx); err != nil {
			return fmt.Errorf("migrate calendar_events index: %w", err)
		}
	}
	// CardDAV stable identity (uid, href, etag, raw_vcard) and local edit tracking.
	for _, col := range []string{
		`uid TEXT NOT NULL DEFAULT ''`,
		`href TEXT NOT NULL DEFAULT ''`,
		`etag TEXT NOT NULL DEFAULT ''`,
		`raw_vcard TEXT NOT NULL DEFAULT ''`,
		`local_dirty INTEGER NOT NULL DEFAULT 0`,
	} {
		if _, err := s.db.Exec(`ALTER TABLE contacts ADD COLUMN ` + col); err != nil {
			if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				return fmt.Errorf("migrate contacts %s: %w", col, err)
			}
		}
	}
	for _, idx := range []string{
		`CREATE INDEX IF NOT EXISTS idx_contacts_book_href ON contacts(address_book_id, href)`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_book_uid ON contacts(address_book_id, uid)`,
	} {
		if _, err := s.db.Exec(idx); err != nil {
			return fmt.Errorf("migrate contacts index: %w", err)
		}
	}
	if _, err := s.db.Exec(`ALTER TABLE messages ADD COLUMN snoozed_until INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("migrate messages.snoozed_until: %w", err)
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_snoozed ON messages(snoozed_until)`); err != nil {
		return fmt.Errorf("migrate idx_messages_snoozed: %w", err)
	}
	// Subscriptions view: a small partial index over newsletter mails only, so the list no longer
	// LIKE-scans headers_json of every message. The WHERE term must match ListSubscriptions verbatim.
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_messages_unsub ON messages(date_unix DESC) WHERE ` + subscriptionHeaderTerm); err != nil {
		return fmt.Errorf("migrate idx_messages_unsub: %w", err)
	}
	if err := s.rethreadOnce(); err != nil {
		return fmt.Errorf("rethread messages: %w", err)
	}
	// Names taken from Outlook headers kept their quotes ('Becker, Thomas'); added in 0.7.43.
	// Guard with instr(...) = 0 so multi-quoted values like `"Acme" & "Beta"` are never corrupted.
	if _, err := s.db.Exec(`UPDATE contacts SET display_name = trim(substr(display_name, 2, length(display_name) - 2))
		WHERE length(display_name) > 2
		  AND (display_name LIKE '''%''' OR display_name LIKE '"%"')
		  AND instr(substr(display_name, 2, length(display_name) - 2), substr(display_name, 1, 1)) = 0`); err != nil {
		return fmt.Errorf("unquote contact names: %w", err)
	}
	if err := s.migrateActivity(); err != nil {
		return fmt.Errorf("migrate activity: %w", err)
	}
	if err := s.ensureOutboxTable(); err != nil {
		return fmt.Errorf("migrate outbox: %w", err)
	}
	if err := s.ensureActionQueue(); err != nil {
		return fmt.Errorf("migrate action queue: %w", err)
	}
	if err := s.migrateFTS(); err != nil {
		return fmt.Errorf("migrate fts: %w", err)
	}
	if err := s.recheckFTS(false); err != nil { // shrink was interrupted
		return fmt.Errorf("check fts: %w", err)
	}
	// Ensure default local writable calendar always exists.
	_, err := s.db.Exec(
		`INSERT OR IGNORE INTO calendars(id, name, source, read_only, color) VALUES(?, ?, 'local', 0, '#7aa2f7')`,
		LocalCalendarID, "Persönlich",
	)
	return err
}

// ftsMigrateBatch is how many messages migrateFTS holds in memory at once (a variable for
// tests).
var ftsMigrateBatch = 500

// migrateFTS rebuilds messages_fts once for each change of its form. fts_fold_v1: foldSearch and
// the tokenizer of createFTS. fts_rowid_v1: every FTS row shares its message's SQLite rowid. This turns per-message FTS deletes/upserts and joins from O(N) full-table
// scans on the unindexed id column into O(log N) rowid lookups.
func (s *Store) migrateFTS() error {
	const flags = `SELECT COUNT(*) FROM kv_meta WHERE k IN ('fts_rowid_v1', 'fts_fold_v1') AND v='1'`
	var done int
	if err := s.db.QueryRow(flags).Scan(&done); err == nil && done == 2 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A DROP does not wait for another process that is writing, an ordinary write does (this one
	// changes nothing). That process may have rebuilt the index meanwhile.
	if _, err := tx.Exec(`DELETE FROM kv_meta WHERE k='fts_lock'`); err != nil {
		return err
	}
	if err := tx.QueryRow(flags).Scan(&done); err == nil && done == 2 {
		return nil
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS messages_fts`); err != nil {
		return err
	}
	if _, err := tx.Exec(createFTS); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO messages_fts(rowid, id, subject, from_addr, to_text, body_text) VALUES(?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	// In rowid batches: holding every body of a large mailbox at once could get a phone's app
	// killed during OpenStore, and the rolled-back migration then repeated on every start.
	type ftsRow struct {
		rowid    int64
		id       string
		subject  string
		from     string
		toJSON   string
		bodyText string
	}
	batch := make([]ftsRow, 0, ftsMigrateBatch)
	last := int64(math.MinInt64)
	for {
		rows, err := tx.Query(`SELECT rowid, id, subject, from_addr, to_json, body_text FROM messages WHERE rowid > ? ORDER BY rowid LIMIT ?`, last, ftsMigrateBatch)
		if err != nil {
			return err
		}
		batch = batch[:0]
		for rows.Next() {
			var r ftsRow
			if err := rows.Scan(&r.rowid, &r.id, &r.subject, &r.from, &r.toJSON, &r.bodyText); err != nil {
				_ = rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range batch {
			var toList []string
			_ = json.Unmarshal([]byte(r.toJSON), &toList)
			if _, err := stmt.Exec(r.rowid, r.id, foldSearch(r.subject), foldSearch(r.from), foldSearch(strings.Join(toList, " ")), foldSearch(r.bodyText)); err != nil {
				return err
			}
		}
		if len(batch) < ftsMigrateBatch {
			break
		}
		last = batch[len(batch)-1].rowid
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO kv_meta(k, v) VALUES('fts_rowid_v1', '1'), ('fts_fold_v1', '1')`); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Idempotency Keys ---

func (s *Store) GetIdempotency(ctx context.Context, key string) (json.RawMessage, bool) {
	if key == "" {
		return nil, false
	}
	var raw string
	if err := s.readDB().QueryRowContext(ctx, `SELECT result_json FROM idempotency_keys WHERE key=?`, key).Scan(&raw); err != nil {
		return nil, false
	}
	return json.RawMessage(raw), true
}

const idempotencyRetention = 30 * 24 * time.Hour

func (s *Store) PutIdempotency(ctx context.Context, key string, result json.RawMessage) {
	if key == "" {
		return
	}
	_, _ = s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO idempotency_keys(key, result_json, created_at) VALUES(?,?,?)`,
		key, string(result), time.Now().Unix(),
	)
}

// PruneIdempotencyKeys deletes stored idempotency entries older than olderThan (default 30 days)
// so the table does not grow without bound over years of use.
func (s *Store) PruneIdempotencyKeys(ctx context.Context, olderThan time.Duration) (int64, error) {
	if olderThan <= 0 {
		olderThan = idempotencyRetention
	}
	cutoff := time.Now().Add(-olderThan).Unix()
	res, err := s.db.ExecContext(ctx, `DELETE FROM idempotency_keys WHERE created_at > 0 AND created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
