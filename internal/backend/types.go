// Package backend is the app's access to the mail engine, the AI layer and the jobs, all in
// the same process: typed calls instead of the former localhost HTTP bridge.
package backend

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	anyllm "github.com/mozilla-ai/any-llm-go"

	"github.com/diver80/mailcove/internal/ai"
	"github.com/diver80/mailcove/internal/config"
	"github.com/diver80/mailcove/internal/triage"
)

// APIError is a failed bridge call. Code is the machine-readable error code the extension /
// bridge put in front of the message ("read_only", "message_changed", "outcome_unknown", …),
// or "" when the message carries none.
type APIError struct {
	Status  int
	Code    string
	Detail  string
	Message string
	Err     error // underlying transport error (e.g. context.DeadlineExceeded), if any
}

func (e *APIError) Error() string { return e.Message }

func (e *APIError) Unwrap() error { return e.Err }

// knownErrorCodes are the codes of the shared RPC contract (§2) plus client-side ones.
var knownErrorCodes = map[string]bool{
	"read_only": true, "device_contact_read_only": true, "account_not_enabled": true, "feature_disabled": true, "cross_account_move": true,
	"not_found": true, "invalid_argument": true, "ambiguous": true,
	"message_changed": true, "conflict": true, "outcome_unknown": true,
	"gcal_reauth": true, "mscal_reauth": true, "mscal_notifies": true, "mscal_teams_notes": true,
	"mscal_signin_unfinished": true, "mscal_import_partial": true,
	ErrCodeOriginalUnavailable: true,
}

// ErrCodeOriginalUnavailable: the attachments and pictures of an older mail are on the server only
// (config.MailboxPolicy.KeepOriginalsDays) and could not be fetched; the detail says why.
const ErrCodeOriginalUnavailable = "original_unavailable"

// ParseErrorCode splits "code: detail" / "feature_disabled:name" into a known code and its detail.
// It returns ("", msg) when msg does not start with a known code.
func ParseErrorCode(msg string) (code, detail string) {
	m := strings.TrimSpace(msg)
	head, rest, found := strings.Cut(m, ":")
	head = strings.TrimSpace(head)
	if knownErrorCodes[head] {
		if found {
			return head, strings.TrimSpace(rest)
		}
		return head, ""
	}
	if !found && knownErrorCodes[m] {
		return m, ""
	}
	return "", m
}

// ErrorCode returns the bridge error code of err ("" if none). A client-side timeout of a
// mutating request reports "outcome_unknown".
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	code, _ := ParseErrorCode(err.Error())
	return code
}

// IsOutcomeUnknown reports whether a mutating request may or may not have been applied
// (server-side 504 "outcome_unknown" or a client-side timeout/cancel after sending).
func IsOutcomeUnknown(err error) bool {
	return ErrorCode(err) == "outcome_unknown"
}

// NewIdempotencyKey returns a random key for compose.draft / compose.send (contract §5).
func NewIdempotencyKey() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("omt-%d", time.Now().UnixNano())
	}
	return "omt-" + hex.EncodeToString(buf[:])
}

// ContentIdempotencyKey derives a stable key from a session nonce and the content, so a retry of
// the same content reuses the key while edited content gets a new one.
func ContentIdempotencyKey(nonce string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(nonce))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return "omt-" + hex.EncodeToString(h.Sum(nil)[:16])
}

type AccountIdentity struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

type Account struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Color      string            `json:"color,omitempty"`
	Quiet      bool              `json:"quiet,omitempty"`
	Identities []AccountIdentity `json:"identities,omitempty"`
}

type Folder struct {
	ID          string   `json:"id"`
	AccountID   string   `json:"accountId"`
	AccountName string   `json:"accountName,omitempty"`
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Type        string   `json:"type,omitempty"`
	SpecialUse  []string `json:"specialUse,omitempty"`
	UnreadCount int      `json:"unreadCount"`
}

type MessageHeader struct {
	ID string `json:"id"`
	// MessageID is the RFC Message-ID without <> (contract §4); used as expectedMessageId.
	MessageID      string   `json:"messageId,omitempty"`
	ThreadID       string   `json:"threadId"`
	AccountID      string   `json:"accountId"`
	FolderID       string   `json:"folderId"`
	Folder         string   `json:"folder"`
	InInbox        bool     `json:"inInbox"`
	Subject        string   `json:"subject"`
	From           string   `json:"from"`
	To             []string `json:"to"`
	CC             []string `json:"cc,omitempty"`
	Date           string   `json:"date"`
	Read           bool     `json:"read"`
	Unread         bool     `json:"unread"`
	Flagged        bool     `json:"flagged"`
	Size           int64    `json:"size"`
	HasAttachments bool     `json:"hasAttachments,omitempty"`
	External       bool     `json:"external,omitempty"`
	SnoozedUntil   int64    `json:"snoozedUntil,omitempty"`
	// Muted: the mail's conversation is muted.
	Muted bool `json:"muted,omitempty"`
	// ThreadCount is the number of mails in this mail's conversation (lists only; 0 = unknown).
	ThreadCount int `json:"threadCount,omitempty"`
	// Snippet is the start of the mail's own text for the list's preview line ("" when the body
	// was not fetched yet or the mail is encrypted).
	Snippet string `json:"snippet,omitempty"`
}

// SubscriptionSummary aggregates messages from a recurring newsletter/sender with List-Unsubscribe metadata.
type SubscriptionSummary struct {
	AccountID         string   `json:"accountId,omitempty"`
	SenderEmail       string   `json:"senderEmail"`
	SenderName        string   `json:"senderName"`
	Count             int      `json:"count"`
	UnreadCount       int      `json:"unreadCount"`
	LatestDateISO     string   `json:"latestDate"`
	LatestMsgID       string   `json:"latestMsgId"`
	MessageIDs        []string `json:"messageIds"`
	UnsubscribeHTTPS  string   `json:"unsubscribeHttps,omitempty"`
	UnsubscribeMailto string   `json:"unsubscribeMailto,omitempty"`
	OneClick          bool     `json:"oneClick,omitempty"`
}

// ConversationMessage is one mail of a conversation: its header and the start of its text.
type ConversationMessage struct {
	MessageHeader
	Snippet string `json:"snippet,omitempty"`
}

// Conversation is a mail's conversation, newest mail first.
type Conversation struct {
	ThreadID string                `json:"threadId"`
	Messages []ConversationMessage `json:"messages"`
}

type Attachment struct {
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	Size        int64  `json:"size"`
	PartName    string `json:"partName"`
}

// AttachmentData carries metadata and (when readable and within size limits) decoded bytes for an
// email attachment fetched without ever decrypting S/MIME or OpenPGP ciphertext.
type AttachmentData struct {
	AccountID   string `json:"accountId"`
	MessageID   string `json:"messageId"`
	Subject     string `json:"subject,omitempty"`
	From        string `json:"from,omitempty"`
	Folder      string `json:"folder,omitempty"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	PartName    string `json:"partName,omitempty"`
	Size        int64  `json:"size"`
	Data        []byte `json:"data,omitempty"`
	Encrypted   bool   `json:"encrypted,omitempty"`
	TooLarge    bool   `json:"tooLarge,omitempty"`
}

// ActivityLogRequest records a metadata-only entry in the local device activity log.
type ActivityLogRequest struct {
	Kind       string `json:"kind"`
	Source     string `json:"source,omitempty"`
	SourceName string `json:"sourceName,omitempty"`
	AccountID  string `json:"accountId,omitempty"`
	MessageID  string `json:"messageId,omitempty"`
	LocalID    string `json:"localId,omitempty"`
	Subject    string `json:"subject,omitempty"`
	Peer       string `json:"peer,omitempty"`
	Folder     string `json:"folder,omitempty"`
	Target     string `json:"target,omitempty"`
	Count      int    `json:"count,omitempty"`
}

type MessageDetail struct {
	MessageHeader
	BCC      []string          `json:"bcc,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	BodyText string            `json:"bodyText"`
	BodyHtml string            `json:"bodyHtml,omitempty"`
	Security MessageSecurity   `json:"security"`
	// SenderBlocked: a blocked-senders rule moves new mails of the sender to the trash.
	SenderBlocked bool           `json:"senderBlocked,omitempty"`
	Attachments   []Attachment   `json:"attachments,omitempty"`
	HasICS        bool           `json:"hasIcs,omitempty"`
	ICSInvite     *CalendarEvent `json:"icsInvite,omitempty"`
	// OriginalMissing: attachments and embedded pictures have to be fetched from the server first.
	OriginalMissing bool `json:"originalMissing,omitempty"`
}

// MessageSecurity says whether a mail is encrypted and signed. Signatures are not verified:
// Signed only means the mail carries one.
type MessageSecurity struct {
	Encrypted bool `json:"encrypted"`
	// Decryption: "none" (not encrypted), "success", "fail" (no key, cancelled) or "skipped"
	// (read without decrypting).
	Decryption            string `json:"decryption,omitempty"`
	Signed                bool   `json:"signed"`
	SMIME                 bool   `json:"smime,omitempty"`
	PGP                   bool   `json:"pgp,omitempty"`
	SignatureValid        bool   `json:"signatureValid,omitempty"`
	SignatureTrusted      bool   `json:"signatureTrusted,omitempty"`
	SignerAddressMismatch bool   `json:"signerAddressMismatch,omitempty"`
	SignerEmail           string `json:"signerEmail,omitempty"`
	SignerSubject         string `json:"signerSubject,omitempty"`
	SignerIssuer          string `json:"signerIssuer,omitempty"`
	SignatureError        string `json:"signatureError,omitempty"`
	Error                 string `json:"error,omitempty"`
}

// Readable reports that the content is there: not encrypted, or decrypted.
func (s MessageSecurity) Readable() bool {
	return !s.Encrypted || s.Decryption == "success"
}

type MessagesFilter struct {
	AccountID       string
	AccountIDs      []string
	FolderID        string
	Query           string
	Unread          *bool
	Flagged         *bool
	HasAttachments  bool
	UnreadOrFlagged bool
	SnoozedOnly     bool
	ExcludeSnoozed  bool
	ExcludeMuted    bool // starred mails stay
	Days            int
	// ByIDs limits the list to IDs (none: no mail), plus starred mails with OrFlagged.
	ByIDs     bool
	IDs       []string
	OrFlagged bool
	Limit     int
	Cursor    string
	// NoTotal saves the engine counting all matches: Total then only says whether there is more.
	NoTotal bool
}

type MessagesPage struct {
	Messages   []MessageHeader `json:"messages"`
	Total      int             `json:"total"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

type MessageOptions struct {
	Format  string // "text" (default), "html" or "both"
	Decrypt bool
}

type MessageActionsRequest struct {
	// ExpectedMessageID makes the extension reject the action with "message_changed" when the
	// mail found under the ID has a different Message-ID (contract §4).
	ExpectedMessageID string `json:"expectedMessageId,omitempty"`
	Read              *bool  `json:"read,omitempty"`
	Flagged           *bool  `json:"flagged,omitempty"`
	MoveToFolderID    string `json:"moveToFolderId,omitempty"`
	MoveToPath        string `json:"moveToPath,omitempty"`
	Trash             bool   `json:"trash,omitempty"`
	// Archive files the mail in the account's archive folder (the identity's archive folder and
	// yearly/monthly layout). Use at most one of Trash, Archive and MoveTo*.
	Archive bool `json:"archive,omitempty"`
	// Permanent lets Trash delete a mail for good that is in the trash already; without it, such a
	// mail stays. The user has to have confirmed it.
	Permanent bool `json:"permanent,omitempty"`
	// Queue applies the action locally at once and sends it to the mail server in the background, so
	// it works offline. The app's own Client sets it; agents get the server's answer.
	Queue bool `json:"queue,omitempty"`
}

// ActionsFailed is the event "mail.actions.failed": the server refused queued actions, whose mails
// are back as they were.
type ActionsFailed struct {
	AccountID string `json:"accountId"`
	Count     int    `json:"count"`
	Error     string `json:"error"`
}

// RemovesFromFolder reports whether the action takes the mail out of its current folder.
func (r MessageActionsRequest) RemovesFromFolder() bool {
	return r.Trash || r.Archive || r.MoveToPath != "" || r.MoveToFolderID != ""
}

// SourceAttachment references an attachment already stored in an existing message
// (e.g. when reopening a draft or forwarding a message with attachments).
type SourceAttachment struct {
	MessageID string `json:"messageId"`
	PartName  string `json:"partName"`
	Name      string `json:"name"`
}

// BatchActionItem identifies one target message for messages.batchActions.
type BatchActionItem struct {
	ID                string `json:"id"`
	ExpectedMessageID string `json:"expectedMessageId,omitempty"`
}

// BatchActionsRequest applies one MessageActionsRequest across many messages in batched IMAP calls.
type BatchActionsRequest struct {
	Items  []BatchActionItem     `json:"items"`
	Action MessageActionsRequest `json:"action"`
	// Batch groups the activity entries (e.g. a triage run's ID); empty: one for several items.
	Batch string `json:"batch,omitempty"`
}

// BatchActionsResponse reports per-item outcomes and resolved target folder paths (for Undo).
type BatchActionsResponse struct {
	OK              bool              `json:"ok"`
	OKIDs           []string          `json:"okIds,omitempty"`
	Failed          int               `json:"failed,omitempty"`
	FirstError      string            `json:"firstError,omitempty"`
	MovedTargetPath map[string]string `json:"movedTargetPath,omitempty"` // msgID -> target IMAP folder path
}

// UndoMoveItem describes one moved/trashed/archived message to restore to its previous folder.
type UndoMoveItem struct {
	AccountID      string `json:"accountId"`
	MessageID      string `json:"messageId"` // RFC Message-ID (without <>)
	FromFolderPath string `json:"fromFolderPath"`
	ToFolderPath   string `json:"toFolderPath"`
	RestoreUnread  bool   `json:"restoreUnread,omitempty"`
}

// UndoMoveRequest moves messages back from ToFolderPath to FromFolderPath on IMAP.
type UndoMoveRequest struct {
	Items []UndoMoveItem `json:"items"`
	Queue bool           `json:"queue,omitempty"` // as in MessageActionsRequest
}

// UndoMoveResponse reports how many messages were restored.
type UndoMoveResponse struct {
	OK          bool     `json:"ok"`
	Restored    int      `json:"restored"`
	RestoredIDs []string `json:"restoredIds,omitempty"`
}

type ComposeRequest struct {
	AccountID         string             `json:"accountId,omitempty"`
	IdentityID        string             `json:"identityId,omitempty"`
	FromEmail         string             `json:"fromEmail,omitempty"`
	FromName          string             `json:"fromName,omitempty"`
	DraftMessageID    string             `json:"draftMessageId,omitempty"`
	To                []string           `json:"to,omitempty"`
	CC                []string           `json:"cc,omitempty"`
	BCC               []string           `json:"bcc,omitempty"`
	Subject           string             `json:"subject,omitempty"`
	Body              string             `json:"body,omitempty"`
	BodyHTML          string             `json:"bodyHtml,omitempty"`
	IsHTML            bool               `json:"isHtml,omitempty"`
	Attachments       []string           `json:"attachments,omitempty"`
	SourceAttachments []SourceAttachment `json:"sourceAttachments,omitempty"`
	ReplyToMessageID  string             `json:"replyToMessageId,omitempty"`
	ReplyType         string             `json:"replyType,omitempty"`
	InReplyTo         string             `json:"inReplyTo,omitempty"`
	References        string             `json:"references,omitempty"`
	OpenWindow        bool               `json:"openWindow,omitempty"`
	// Sign: "on", "off" or "" (the identity's default). A reply to an encrypted
	// mail is always encrypted; a silent draft of it opens its window instead (Reason
	// "encrypted_reply" in the result).
	Sign       string `json:"sign,omitempty"`
	Encrypt    bool   `json:"encrypt,omitempty"`
	CryptoTech string `json:"cryptoTech,omitempty"` // "" = auto, "smime", "pgp"
	// IdempotencyKey deduplicates retries (contract §5). ComposeDraft/ComposeSend fill in a
	// random key when empty; callers that may retry should set a stable one.
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	// SendAt (unix seconds) sends the mail later: the engine keeps it in its outbox until then.
	// 0 or a past time sends at once.
	SendAt int64 `json:"sendAt,omitempty"`
	// UndoSeconds keeps a mail sent now in the outbox that long, so it can be taken back
	// (OutboxReclaim). The result then has Scheduled and Undo.
	UndoSeconds int `json:"undoSeconds,omitempty"`
	// ArchiveMessageID is a mail in the inbox (the one being answered) that moves to the archive
	// once this one was really sent. compose.send only.
	ArchiveMessageID string `json:"archiveMessageId,omitempty"`
	// AlwaysBCC adds the account's "always BCC" addresses: for drafts nobody saw in the compose
	// window, which shows them in its BCC field instead.
	AlwaysBCC bool `json:"alwaysBcc,omitempty"`
}

// ComposeResult is the part of a compose.draft / compose.send result the app shows.
type ComposeResult struct {
	WindowOpened bool   `json:"windowOpened"`
	MessageID    string `json:"messageId,omitempty"`
	DraftID      string `json:"draftId,omitempty"`
	Queued       bool   `json:"queued,omitempty"`
	OutboxID     string `json:"outboxId,omitempty"`
	// Reason "encrypted_reply": a reply to an encrypted mail was opened for editing instead of
	// being saved silently, so that it stays encrypted.
	Reason   string           `json:"reason,omitempty"`
	Security *ComposeSecurity `json:"security,omitempty"`
	// SentCopyFailed: the mail went out, but its copy could not be stored in the Sent folder.
	SentCopyFailed bool `json:"sentCopyFailed,omitempty"`
	// Scheduled: the mail waits in the outbox until ScheduledAt (unix seconds).
	Scheduled   bool  `json:"scheduled,omitempty"`
	ScheduledAt int64 `json:"scheduledAt,omitempty"`
	Undo        bool  `json:"undo,omitempty"` // until then it can be taken back
}

// OutboxResult is the event "outbox.result": how sending a mail after its undo countdown went.
// Status is "sent" or the outbox status it has now.
type OutboxResult struct {
	ID             string `json:"id"`
	Subject        string `json:"subject"`
	Status         string `json:"status"`
	Error          string `json:"error,omitempty"`
	SentCopyFailed bool   `json:"sentCopyFailed,omitempty"`
}

// BackupFilter is a filter rule in a backup file.
type BackupFilter struct {
	ID         string                   `json:"id"`
	AccountID  string                   `json:"accountId"`
	Name       string                   `json:"name"`
	Enabled    bool                     `json:"enabled"`
	MatchAll   bool                     `json:"matchAll"`
	Conditions []triage.NativeCondition `json:"conditions"`
	Actions    []FilterActionSpec       `json:"actions"`
}

// OutboxEntry describes a queued or failed outgoing email in the local offline outbox.
type OutboxEntry struct {
	ID             string   `json:"id"`
	AccountID      string   `json:"accountId"`
	FromEmail      string   `json:"fromEmail"`
	Recipients     []string `json:"recipients"`
	Subject        string   `json:"subject"`
	DraftMessageID string   `json:"draftMessageId,omitempty"`
	Status         string   `json:"status"`
	Attempts       int      `json:"attempts"`
	LastError      string   `json:"lastError,omitempty"`
	CreatedAt      int64    `json:"createdAt"`
	NextRetryAt    int64    `json:"nextRetryAt"`
	// ScheduledAt (unix seconds) is when a "send later" mail goes out (0: at once).
	ScheduledAt int64 `json:"scheduledAt,omitempty"`
	// Undo: ScheduledAt ends the undo countdown of a mail sent now. HeldAt (unix seconds) is when
	// that countdown was stopped (0: it runs).
	Undo   bool  `json:"undo,omitempty"`
	HeldAt int64 `json:"heldAt,omitempty"`
}

// ComposeSecurity is what was applied: Technology "OpenPGP" or "S/MIME", "" without a key.
type ComposeSecurity struct {
	Technology string `json:"technology"`
	Signed     bool   `json:"signed"`
	Encrypted  bool   `json:"encrypted"`
}

// ParseComposeResult reads a compose result; unknown or empty input gives the zero value.
func ParseComposeResult(raw json.RawMessage) ComposeResult {
	var res ComposeResult
	_ = json.Unmarshal(raw, &res)
	return res
}

type Calendar struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	ReadOnly bool   `json:"readOnly"`
	Color    string `json:"color,omitempty"`
}

type CalendarEvent struct {
	ID          string `json:"id"`
	CalendarID  string `json:"calendarId"`
	Calendar    string `json:"calendarName,omitempty"`
	Title       string `json:"title"`
	Start       string `json:"start"`
	End         string `json:"end"`
	AllDay      bool   `json:"allDay"`
	Location    string `json:"location,omitempty"`
	Description string `json:"description,omitempty"`
	ReadOnly    bool   `json:"readOnly,omitempty"`
	// RecurrenceID identifies one occurrence of a recurring series ("" for single events and
	// series masters); IsRecurring marks events that belong to a series (contract §7).
	RecurrenceID   string `json:"recurrenceId,omitempty"`
	RecurrenceRule string `json:"rrule,omitempty"`
	IsRecurring    bool   `json:"isRecurring,omitempty"`
	// UID is the iCalendar UID of the event's series: its occurrences and overrides share it.
	UID string `json:"uid,omitempty"`
	// NextStart/NextEnd (invitations to a series only): the next occurrence from now when the
	// series began earlier, so the invitation card and its conflict check show the meeting to come.
	NextStart      string          `json:"nextStart,omitempty"`
	NextEnd        string          `json:"nextEnd,omitempty"`
	Organizer      string          `json:"organizer,omitempty"` // "Name <email>" or the address
	Attendees      []EventAttendee `json:"attendees,omitempty"`
	ResponseStatus string          `json:"responseStatus,omitempty"` // "", "accepted", "tentative", "declined", "needsAction", "imported"
	InCalendarName string          `json:"inCalendarName,omitempty"`
	// Method is the iTIP method of an invitation mail: REQUEST, REPLY (Attendees[0] answered
	// ResponseStatus), CANCEL.
	Method string `json:"method,omitempty"`
	// AttendeesFromMail: the invitation listed nobody, Attendees are the mail's recipients.
	AttendeesFromMail bool `json:"attendeesFromMail,omitempty"`
	// CanNotify: the event has attendees and one of the own addresses organizes it, so changes
	// and a deletion can be sent to them.
	CanNotify bool `json:"canNotify,omitempty"`
	// CanDecline: an invitation someone else organizes in a writable calendar; deleting it can
	// send the organizer a decline.
	CanDecline bool `json:"canDecline,omitempty"`
	// InviteError (create and update answers only): the event is saved, but mailing the
	// attendees failed.
	InviteError string `json:"inviteError,omitempty"`
	// ReminderMinutes is the reminder before the start: 0 the app's default
	// (DefaultReminderMinutes), ReminderNone none, else minutes.
	ReminderMinutes int `json:"reminderMinutes,omitempty"`
}

// EventAttendee is one invited person of an event.
type EventAttendee struct {
	Email  string `json:"email"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"` // "accepted", "tentative", "declined", "needsAction", ""
}

// Display is "Name <email>", or the address alone.
func (a EventAttendee) Display() string {
	if n := strings.TrimSpace(a.Name); n != "" && !strings.EqualFold(n, a.Email) {
		return n + " <" + a.Email + ">"
	}
	return a.Email
}

// ReminderNone (CalendarEvent.ReminderMinutes) turns an event's reminder off;
// DefaultReminderMinutes is the reminder of events that set none when the settings say nothing.
const (
	ReminderNone           = -1
	DefaultReminderMinutes = 15
)

// ReminderLead is how long before its start an event reminds, false for none. defaultMin is the
// reminder of events that set none (the settings' choice; 0: none). A declined event does not
// remind.
func (ev CalendarEvent) ReminderLead(defaultMin int) (time.Duration, bool) {
	switch {
	case ev.ResponseStatus == "declined", ev.ReminderMinutes == ReminderNone:
		return 0, false
	case ev.ReminderMinutes > 0:
		return time.Duration(ev.ReminderMinutes) * time.Minute, true
	case defaultMin > 0:
		return time.Duration(defaultMin) * time.Minute, true
	}
	return 0, false
}

type CalendarEventsResponse struct {
	Supported bool            `json:"supported"`
	Events    []CalendarEvent `json:"events"`
}

type CreateCalendarEventRequest struct {
	CalendarID     string `json:"calendarId,omitempty"`
	Title          string `json:"title"`
	Start          string `json:"start"`
	End            string `json:"end,omitempty"`
	AllDay         bool   `json:"allDay,omitempty"`
	Location       string `json:"location,omitempty"`
	Description    string `json:"description,omitempty"`
	RecurrenceRule string `json:"rrule,omitempty"`
	// ReminderMinutes as in CalendarEvent (kept for local and CalDAV calendars).
	ReminderMinutes int `json:"reminderMinutes,omitempty"`
	// Attendees are invited; SendInvites mails them the invitation (Google sends it itself,
	// for local and CalDAV calendars it goes out from AccountID, or the default account).
	Attendees   []EventAttendee `json:"attendees,omitempty"`
	SendInvites bool            `json:"sendInvites,omitempty"`
	AccountID   string          `json:"accountId,omitempty"`
	// AddMeet asks Google for a Meet link (Google calendars only).
	AddMeet bool `json:"addMeet,omitempty"`
}

// Calendar delete/update scopes (contract §7).
const (
	ScopeOccurrence = "occurrence"
	ScopeSeries     = "series"
)

type AddressBook struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ReadOnly bool   `json:"readOnly"`
	Type     string `json:"type,omitempty"`
}

type ContactRecord struct {
	ID            string `json:"id,omitempty"`
	AddressBookID string `json:"addressBookId,omitempty"`
	DisplayName   string `json:"displayName,omitempty"`
	FirstName     string `json:"firstName,omitempty"`
	LastName      string `json:"lastName,omitempty"`
	Email         string `json:"email,omitempty"`
	SecondEmail   string `json:"secondEmail,omitempty"`
	Phone         string `json:"phone,omitempty"`
	Mobile        string `json:"mobile,omitempty"`
	Company       string `json:"company,omitempty"`
	JobTitle      string `json:"jobTitle,omitempty"`
	Website       string `json:"website,omitempty"`
	Address       string `json:"address,omitempty"`
	Notes         string `json:"notes,omitempty"`
}

type ContactsSearchResponse struct {
	Supported    bool            `json:"supported"`
	AddressBooks []AddressBook   `json:"addressBooks"`
	Contacts     []ContactRecord `json:"contacts"`
}

type ContactUpsertRequest struct {
	ContactID     string        `json:"contactId,omitempty"`
	AddressBookID string        `json:"addressBookId,omitempty"`
	Mode          string        `json:"mode,omitempty"` // "create" | "enrich"
	Contact       ContactRecord `json:"contact"`
}

type ContactUpsertResponse struct {
	OK      bool          `json:"ok"`
	Action  string        `json:"action,omitempty"` // "imported" | "enriched"
	Contact ContactRecord `json:"contact"`
}

type AIProvidersResponse struct {
	Providers   []ai.ProviderDescriptor `json:"providers"`
	Agent       config.ProviderConfig   `json:"agent"`
	Classifier  config.ProviderConfig   `json:"classifier"`
	Models      []anyllm.Model          `json:"models,omitempty"`
	ModelsError string                  `json:"modelsError,omitempty"`
}

type FilterListResponse struct {
	Supported bool                  `json:"supported"`
	Filters   []triage.NativeFilter `json:"filters"`
}

type FilterActionSpec struct {
	Type             string `json:"type"` // "moveToFolder", "copyToFolder", "markRead", "delete", "stopExecution"
	TargetFolderPath string `json:"targetFolderPath,omitempty"`
	TargetFolderURI  string `json:"targetFolderUri,omitempty"`
}

type FilterUpsertRequest struct {
	Mode         string                   `json:"mode,omitempty"` // "create" (always new, name uniquified), "replace", "append_conditions", "toggle"
	AccountID    string                   `json:"accountId"`
	Name         string                   `json:"name"`
	ExistingName string                   `json:"existingName,omitempty"`
	Enabled      bool                     `json:"enabled"`
	MatchAll     bool                     `json:"matchAll"`
	CreateFolder bool                     `json:"createFolder,omitempty"`
	Conditions   []triage.NativeCondition `json:"conditions"`
	Actions      []FilterActionSpec       `json:"actions"`
}

type FilterUpsertResponse struct {
	OK     bool                `json:"ok"`
	Filter triage.NativeFilter `json:"filter"`
}

type FilterRunResponse struct {
	OK       bool `json:"ok"`
	Executed int  `json:"executed"`
}
