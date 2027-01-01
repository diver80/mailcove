package mailengine

import (
	"fmt"
	"io"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// collectFetch is FetchCommand.Collect for fetches with message contents. go-imap hands the
// connection's buffer back to its reader when a content ends early because the connection broke, but
// Collect and Close then read on from the same buffer, at the same time as that reader: a data race
// that can panic. Here the first short content ends the fetch and the connection, and nothing more is
// read from either.
func collectFetch(c *imapclient.Client, set imap.NumSet, opts *imap.FetchOptions) ([]*imapclient.FetchMessageBuffer, error) {
	cmd := c.Fetch(set, opts)
	var out []*imapclient.FetchMessageBuffer
	for {
		msg := cmd.Next()
		if msg == nil {
			return out, cmd.Close()
		}
		buf := &imapclient.FetchMessageBuffer{SeqNum: msg.SeqNum}
		for item := msg.Next(); item != nil; item = msg.Next() {
			if err := addFetchItem(buf, item); err != nil {
				_ = c.Close()
				return out, fmt.Errorf("connection lost while reading a message: %w", err)
			}
		}
		out = append(out, buf)
	}
}

// addFetchItem stores what collectFetch's callers ask for; other data is left out.
func addFetchItem(buf *imapclient.FetchMessageBuffer, item imapclient.FetchItemData) error {
	switch item := item.(type) {
	case imapclient.FetchItemDataBodySection:
		var b []byte
		if item.Literal != nil {
			var err error
			if b, err = io.ReadAll(item.Literal); err != nil {
				return err
			}
			if int64(len(b)) < item.Literal.Size() {
				return io.ErrUnexpectedEOF // ReadAll takes the broken connection's EOF for the end
			}
		}
		buf.BodySection = append(buf.BodySection, imapclient.FetchBodySectionBuffer{Section: item.Section, Bytes: b})
	case imapclient.FetchItemDataBinarySection:
		return fmt.Errorf("collectFetch does not read BINARY sections") // Next would drain it
	case imapclient.FetchItemDataFlags:
		buf.Flags = item.Flags
	case imapclient.FetchItemDataEnvelope:
		buf.Envelope = item.Envelope
	case imapclient.FetchItemDataInternalDate:
		buf.InternalDate = item.Time
	case imapclient.FetchItemDataRFC822Size:
		buf.RFC822Size = item.Size
	case imapclient.FetchItemDataUID:
		buf.UID = item.UID
	}
	return nil
}
