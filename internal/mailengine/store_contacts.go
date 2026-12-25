package mailengine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diver80/mailcove/internal/backend"
)

// --- Contacts ---

func (s *Store) SearchContacts(ctx context.Context, query string) ([]backend.ContactRecord, error) {
	return s.listContacts(ctx, query, 500)
}

func (s *Store) GetContact(ctx context.Context, id string) (backend.ContactRecord, error) {
	var c backend.ContactRecord
	row := s.readDB().QueryRowContext(ctx, `SELECT id, address_book_id, display_name, first_name, last_name, email, second_email, phone, mobile, company, job_title, website, address, notes FROM contacts WHERE id=?`, id)
	err := row.Scan(&c.ID, &c.AddressBookID, &c.DisplayName, &c.FirstName, &c.LastName, &c.Email, &c.SecondEmail, &c.Phone, &c.Mobile, &c.Company, &c.JobTitle, &c.Website, &c.Address, &c.Notes)
	return c, err
}

func (s *Store) DeleteContactsByAddressBook(ctx context.Context, bookID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM contacts WHERE address_book_id=?`, bookID)
	return err
}

// DeleteMissingAddressBookContacts removes rows of bookID that the server no longer returned.
// Rows with a pending local edit (local_dirty=1: saved offline or a failed PUT) are kept, so a
// contact that never reached the server is not mistaken for one deleted remotely.
func (s *Store) DeleteMissingAddressBookContacts(ctx context.Context, bookID string, keepIDs map[string]bool) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM contacts WHERE address_book_id=? AND local_dirty=0`, bookID)
	if err != nil {
		return err
	}
	var toDelete []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil && !keepIDs[id] {
			toDelete = append(toDelete, id)
		}
	}
	_ = rows.Close()
	for _, id := range toDelete {
		if _, derr := s.db.ExecContext(ctx, `DELETE FROM contacts WHERE id=?`, id); derr != nil {
			return derr
		}
	}
	return nil
}

// ListDirtyAddressBookContacts returns the contacts of bookID with a pending local edit
// (local_dirty=1) that still need to be uploaded to the CardDAV server.
func (s *Store) ListDirtyAddressBookContacts(ctx context.Context, bookID string) ([]backend.ContactRecord, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id, address_book_id, display_name, first_name, last_name, email, second_email, phone, mobile, company, job_title, website, address, notes FROM contacts WHERE address_book_id=? AND local_dirty=1 ORDER BY id`, bookID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []backend.ContactRecord
	for rows.Next() {
		var c backend.ContactRecord
		if err := rows.Scan(&c.ID, &c.AddressBookID, &c.DisplayName, &c.FirstName, &c.LastName, &c.Email, &c.SecondEmail, &c.Phone, &c.Mobile, &c.Company, &c.JobTitle, &c.Website, &c.Address, &c.Notes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ListAllContacts returns all locally stored contacts without a row cap (used for VCF export).
func (s *Store) ListAllContacts(ctx context.Context) ([]backend.ContactRecord, error) {
	return s.listContacts(ctx, "", 0)
}

func (s *Store) listContacts(ctx context.Context, query string, limit int) ([]backend.ContactRecord, error) {
	q := `SELECT id, address_book_id, display_name, first_name, last_name, email, second_email, phone, mobile, company, job_title, website, address, notes FROM contacts`
	var args []any
	if t := strings.TrimSpace(query); t != "" {
		like := "%" + t + "%"
		q += ` WHERE display_name LIKE ? OR email LIKE ? OR second_email LIKE ? OR phone LIKE ? OR mobile LIKE ? OR company LIKE ? OR first_name LIKE ? OR last_name LIKE ?`
		args = append(args, like, like, like, like, like, like, like, like)
	}
	q += ` ORDER BY lower(display_name), lower(email)`
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	rows, err := s.readDB().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []backend.ContactRecord
	for rows.Next() {
		var c backend.ContactRecord
		if err := rows.Scan(&c.ID, &c.AddressBookID, &c.DisplayName, &c.FirstName, &c.LastName, &c.Email, &c.SecondEmail, &c.Phone, &c.Mobile, &c.Company, &c.JobTitle, &c.Website, &c.Address, &c.Notes); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) UpsertContact(ctx context.Context, req backend.ContactUpsertRequest) (backend.ContactRecord, string, error) {
	c := req.Contact
	if c.AddressBookID == "" {
		c.AddressBookID = req.AddressBookID
	}
	if c.AddressBookID == "" {
		c.AddressBookID = LocalAddressBookID
	}
	action := "imported"
	if req.ContactID != "" {
		c.ID = req.ContactID
	}
	// If enriching or matching existing email, merge missing fields without clobbering existing values.
	var existing backend.ContactRecord
	var found bool
	if c.ID != "" {
		row := s.db.QueryRowContext(ctx, `SELECT id, address_book_id, display_name, first_name, last_name, email, second_email, phone, mobile, company, job_title, website, address, notes FROM contacts WHERE id=?`, c.ID)
		if err := row.Scan(&existing.ID, &existing.AddressBookID, &existing.DisplayName, &existing.FirstName, &existing.LastName, &existing.Email, &existing.SecondEmail, &existing.Phone, &existing.Mobile, &existing.Company, &existing.JobTitle, &existing.Website, &existing.Address, &existing.Notes); err == nil {
			found = true
		}
	} else if c.Email != "" {
		// Scope email matching strictly to the same address book so remote books never hijack
		// or merge pre-existing local contacts.
		row := s.db.QueryRowContext(ctx, `SELECT id, address_book_id, display_name, first_name, last_name, email, second_email, phone, mobile, company, job_title, website, address, notes FROM contacts WHERE address_book_id=? AND lower(email)=lower(?) LIMIT 1`, c.AddressBookID, c.Email)
		if err := row.Scan(&existing.ID, &existing.AddressBookID, &existing.DisplayName, &existing.FirstName, &existing.LastName, &existing.Email, &existing.SecondEmail, &existing.Phone, &existing.Mobile, &existing.Company, &existing.JobTitle, &existing.Website, &existing.Address, &existing.Notes); err == nil {
			found = true
		}
	}
	c.DisplayName = cleanContactName(c.DisplayName)
	if found {
		action = "enriched"
		c.ID = existing.ID
		c.AddressBookID = existing.AddressBookID
		c.DisplayName = keepOrFill(existing.DisplayName, c.DisplayName)
		c.FirstName = keepOrFill(existing.FirstName, c.FirstName)
		c.LastName = keepOrFill(existing.LastName, c.LastName)
		c.Email = keepOrFill(existing.Email, c.Email)
		c.SecondEmail = keepOrFill(existing.SecondEmail, c.SecondEmail)
		c.Phone = keepOrFill(existing.Phone, c.Phone)
		c.Mobile = keepOrFill(existing.Mobile, c.Mobile)
		c.Company = keepOrFill(existing.Company, c.Company)
		c.JobTitle = keepOrFill(existing.JobTitle, c.JobTitle)
		c.Website = keepOrFill(existing.Website, c.Website)
		c.Address = keepOrFill(existing.Address, c.Address)
		c.Notes = keepOrFill(existing.Notes, c.Notes)
	} else if c.ID == "" {
		c.ID = "ct-" + randomHex(8)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO contacts(
			id, address_book_id, display_name, first_name, last_name, email, second_email,
			phone, mobile, company, job_title, website, address, notes, updated_at
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			address_book_id=excluded.address_book_id,
			display_name=excluded.display_name,
			first_name=excluded.first_name,
			last_name=excluded.last_name,
			email=excluded.email,
			second_email=excluded.second_email,
			phone=excluded.phone,
			mobile=excluded.mobile,
			company=excluded.company,
			job_title=excluded.job_title,
			website=excluded.website,
			address=excluded.address,
			notes=excluded.notes,
			updated_at=excluded.updated_at`,
		c.ID, c.AddressBookID, c.DisplayName, c.FirstName, c.LastName, c.Email, c.SecondEmail,
		c.Phone, c.Mobile, c.Company, c.JobTitle, c.Website, c.Address, c.Notes, now,
	)
	return c, action, err
}

// GetContactDAVMeta returns the stored CardDAV identity and concurrency metadata for contact id.
func (s *Store) GetContactDAVMeta(ctx context.Context, id string) (ContactDAVMeta, error) {
	var m ContactDAVMeta
	var dirty int
	err := s.readDB().QueryRowContext(ctx, `SELECT uid, href, etag, raw_vcard, local_dirty FROM contacts WHERE id=?`, id).
		Scan(&m.UID, &m.Href, &m.ETag, &m.RawVCard, &dirty)
	m.LocalDirty = dirty != 0
	return m, err
}

// SetContactDAVMeta updates CardDAV identity and concurrency metadata for contact id.
func (s *Store) SetContactDAVMeta(ctx context.Context, id string, meta ContactDAVMeta) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE contacts SET uid=?, href=?, etag=?, raw_vcard=?, local_dirty=? WHERE id=?`,
		meta.UID, meta.Href, meta.ETag, meta.RawVCard, boolInt(meta.LocalDirty), id)
	return err
}

// SetContactLocalDirty marks or clears the pending-local-edit flag for contact id.
func (s *Store) SetContactLocalDirty(ctx context.Context, id string, dirty bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE contacts SET local_dirty=? WHERE id=?`, boolInt(dirty), id)
	return err
}

// SyncCardDAVContact applies a remotely fetched CardDAV contact strictly within bookID.
// Matching keys are (bookID, href) first, then (bookID, uid), and never cross address books.
// Remote values win unless a local edit is pending against the exact same unchanged ETag.
func (s *Store) SyncCardDAVContact(ctx context.Context, bookID string, remote CardDAVContact) (backend.ContactRecord, error) {
	c := remote.Contact
	c.AddressBookID = bookID
	c.DisplayName = cleanContactName(c.DisplayName)
	c.Email = strings.TrimSpace(c.Email)
	c.SecondEmail = strings.TrimSpace(c.SecondEmail)
	c.FirstName = strings.TrimSpace(c.FirstName)
	c.LastName = strings.TrimSpace(c.LastName)
	if c.DisplayName == "" {
		c.DisplayName = strings.TrimSpace(c.FirstName + " " + c.LastName)
	}
	if c.DisplayName == "" {
		c.DisplayName = c.Email
	}

	var existingID, existingETag string
	var existingDirty int
	var found bool
	if remote.Href != "" {
		if err := s.db.QueryRowContext(ctx,
			`SELECT id, etag, local_dirty FROM contacts WHERE address_book_id=? AND href=? LIMIT 1`,
			bookID, remote.Href).Scan(&existingID, &existingETag, &existingDirty); err == nil {
			found = true
		}
	}
	if !found && remote.UID != "" {
		if err := s.db.QueryRowContext(ctx,
			`SELECT id, etag, local_dirty FROM contacts WHERE address_book_id=? AND uid=? LIMIT 1`,
			bookID, remote.UID).Scan(&existingID, &existingETag, &existingDirty); err == nil {
			found = true
		}
	}
	if !found && c.Email != "" {
		// Legacy upgrade fallback: only match rows inside the SAME CardDAV book that have no href/uid yet.
		if err := s.db.QueryRowContext(ctx,
			`SELECT id, etag, local_dirty FROM contacts WHERE address_book_id=? AND href='' AND uid='' AND lower(email)=lower(?) LIMIT 1`,
			bookID, c.Email).Scan(&existingID, &existingETag, &existingDirty); err == nil {
			found = true
		}
	}

	if found {
		c.ID = existingID
		// Preserve pending local edit only when server ETag has not changed.
		if existingDirty != 0 && existingETag != "" && remote.ETag == existingETag {
			kept, err := s.GetContact(ctx, existingID)
			if err == nil {
				return kept, nil
			}
		}
	} else {
		c.ID = "ct-" + randomHex(8)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO contacts(
			id, address_book_id, display_name, first_name, last_name, email, second_email,
			phone, mobile, company, job_title, website, address, notes, updated_at,
			uid, href, etag, raw_vcard, local_dirty
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0)
		ON CONFLICT(id) DO UPDATE SET
			address_book_id=excluded.address_book_id,
			display_name=excluded.display_name,
			first_name=excluded.first_name,
			last_name=excluded.last_name,
			email=excluded.email,
			second_email=excluded.second_email,
			phone=excluded.phone,
			mobile=excluded.mobile,
			company=excluded.company,
			job_title=excluded.job_title,
			website=excluded.website,
			address=excluded.address,
			notes=excluded.notes,
			updated_at=excluded.updated_at,
			uid=excluded.uid,
			href=excluded.href,
			etag=excluded.etag,
			raw_vcard=excluded.raw_vcard,
			local_dirty=0`,
		c.ID, bookID, c.DisplayName, c.FirstName, c.LastName, c.Email, c.SecondEmail,
		strings.TrimSpace(c.Phone), strings.TrimSpace(c.Mobile), strings.TrimSpace(c.Company),
		strings.TrimSpace(c.JobTitle), strings.TrimSpace(c.Website), strings.TrimSpace(c.Address),
		strings.TrimSpace(c.Notes), now,
		remote.UID, remote.Href, remote.ETag, remote.RawVCard,
	)
	return c, err
}

// UpdateContactFromRemote overwrites contact id with the latest remote CardDAV version (e.g. after 412 conflict).
func (s *Store) UpdateContactFromRemote(ctx context.Context, id, bookID string, remote CardDAVContact) (backend.ContactRecord, error) {
	c := remote.Contact
	c.ID = id
	c.AddressBookID = bookID
	c.DisplayName = cleanContactName(c.DisplayName)
	c.Email = strings.TrimSpace(c.Email)
	c.SecondEmail = strings.TrimSpace(c.SecondEmail)
	c.FirstName = strings.TrimSpace(c.FirstName)
	c.LastName = strings.TrimSpace(c.LastName)
	if c.DisplayName == "" {
		c.DisplayName = strings.TrimSpace(c.FirstName + " " + c.LastName)
	}
	if c.DisplayName == "" {
		c.DisplayName = c.Email
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		UPDATE contacts SET
			display_name=?, first_name=?, last_name=?, email=?, second_email=?,
			phone=?, mobile=?, company=?, job_title=?, website=?, address=?, notes=?,
			updated_at=?, uid=?, href=?, etag=?, raw_vcard=?, local_dirty=0
		WHERE id=?`,
		c.DisplayName, c.FirstName, c.LastName, c.Email, c.SecondEmail,
		strings.TrimSpace(c.Phone), strings.TrimSpace(c.Mobile), strings.TrimSpace(c.Company),
		strings.TrimSpace(c.JobTitle), strings.TrimSpace(c.Website), strings.TrimSpace(c.Address),
		strings.TrimSpace(c.Notes), now,
		remote.UID, remote.Href, remote.ETag, remote.RawVCard, id,
	)
	return c, err
}

func keepOrFill(existing, incoming string) string {
	if strings.TrimSpace(existing) != "" {
		return existing
	}
	return strings.TrimSpace(incoming)
}
