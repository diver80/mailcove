// Package mimesigned locates the two body parts of an RFC 1847 multipart/signed entity with
// exactly the rules of the MIME parser that renders, indexes and stores mail (go-message).
//
// Signature verification (OpenPGP and S/MIME) must run over the same bytes that are later
// shown under a "signature valid" badge. A hand-rolled locator that differs from the renderer
// (for example by matching "--boundary" inside the preamble, or by ending part 1 at a
// "--boundaryX" line) lets an attacker wrap a genuinely signed part in a mail whose rendered
// part 1 is attacker text. Split therefore mirrors go-message's delimiter rules and then
// cross-checks part 1 against go-message's own multipart reader; any disagreement fails closed.
package mimesigned

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/emersion/go-message"
	"github.com/emersion/go-message/textproto"
)

var (
	// ErrNotSigned reports that the top-level entity is not multipart/signed.
	ErrNotSigned = errors.New("keine multipart/signed Nachricht")
	// ErrPartCount reports a multipart/signed entity with more than two body parts.
	ErrPartCount = errors.New("multipart/signed darf genau 2 Teile enthalten")
)

// Parts is a split multipart/signed entity.
type Parts struct {
	// Params are the Content-Type parameters of the multipart/signed entity (lower-case keys).
	Params map[string]string
	// Signed holds the exact raw bytes of body part 1 (its MIME headers and body), without the
	// line break that RFC 2046 §5.1.1 assigns to the following boundary delimiter.
	Signed []byte
	// SigHeader is the MIME header of body part 2 (the signature).
	SigHeader textproto.Header
	// SigBody is the raw, still transfer-encoded body of part 2.
	SigBody []byte
}

// Params returns the Content-Type parameters when raw's top-level entity is multipart/signed,
// read with the same header parser the renderer uses.
func Params(raw []byte) (map[string]string, bool) {
	_, params, ok := topLevel(raw)
	return params, ok
}

func topLevel(raw []byte) (bodyOff int, params map[string]string, ok bool) {
	r := bytes.NewReader(raw)
	br := bufio.NewReader(r)
	h, err := textproto.ReadHeader(br)
	if err != nil {
		return 0, nil, false
	}
	mh := message.Header{Header: h}
	mt, params, _ := mh.ContentType()
	if !strings.EqualFold(mt, "multipart/signed") {
		return 0, nil, false
	}
	if params == nil {
		params = map[string]string{}
	}
	return len(raw) - r.Len() - br.Buffered(), params, true
}

// Split locates both parts of the multipart/signed entity raw (a full message or a MIME
// entity). maxSigBytes bounds the size of the signature part.
func Split(raw []byte, maxSigBytes int64) (*Parts, error) {
	bodyOff, params, ok := topLevel(raw)
	if !ok {
		return nil, ErrNotSigned
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, fmt.Errorf("multipart/signed ohne Boundary")
	}
	body := raw[bodyOff:]

	start, end, err := locateFirstPart(body, boundary)
	if err != nil {
		return nil, err
	}
	signed := body[start:end]

	// Cross-check part 1 with the renderer's multipart reader: same header fields, header block
	// fully consumed, identical body bytes. Anything else is a parser differential → reject.
	mr := textproto.NewMultipartReader(bytes.NewReader(body), boundary)
	p1, err := mr.NextPart()
	if err != nil {
		return nil, fmt.Errorf("multipart/signed Teil 1 nicht lesbar: %w", err)
	}
	body1, err := io.ReadAll(p1)
	if err != nil {
		return nil, fmt.Errorf("multipart/signed Teil 1 nicht lesbar: %w", err)
	}
	if !samePart(signed, p1.Header, body1) {
		return nil, fmt.Errorf("multipart/signed Teil 1 mehrdeutig begrenzt")
	}

	p2, err := mr.NextPart()
	if err != nil {
		return nil, fmt.Errorf("Signatur-Teil nicht lesbar: %w", err)
	}
	sig, err := io.ReadAll(io.LimitReader(p2, maxSigBytes+1))
	if err != nil {
		return nil, fmt.Errorf("Signatur-Teil nicht lesbar: %w", err)
	}
	if int64(len(sig)) > maxSigBytes {
		return nil, fmt.Errorf("Signatur-Teil zu groß")
	}
	// RFC 1847 §2.1: exactly two body parts; also rejects a missing closing delimiter.
	if _, err := mr.NextPart(); err != io.EOF {
		return nil, ErrPartCount
	}
	return &Parts{Params: params, Signed: signed, SigHeader: p2.Header, SigBody: sig}, nil
}

// locateFirstPart mirrors go-message textproto.MultipartReader: the first delimiter is a whole
// line "--boundary" + optional LWSP + line break (a bare LF switches to LF mode); part 1 ends at
// the first nl+"--boundary" that is followed by SP, HTAB, CR, LF, "-" or the end of input.
func locateFirstPart(body []byte, boundary string) (start, end int, err error) {
	dash := []byte("--" + boundary)
	dashDash := []byte("--" + boundary + "--")
	nl := []byte("\r\n")
	start = -1
	for pos := 0; pos < len(body); {
		i := bytes.IndexByte(body[pos:], '\n')
		if i < 0 {
			break
		}
		line := body[pos : pos+i+1]
		next := pos + i + 1
		if bytes.HasPrefix(line, dash) {
			rest := skipLWSP(line[len(dash):])
			if len(rest) == 1 && rest[0] == '\n' {
				nl = nl[1:]
			}
			if bytes.Equal(rest, nl) {
				start = next
				break
			}
		}
		if bytes.HasPrefix(line, dashDash) {
			if rest := skipLWSP(line[len(dashDash):]); len(rest) == 0 || bytes.Equal(rest, nl) {
				break
			}
		}
		pos = next
	}
	if start < 0 {
		return 0, 0, fmt.Errorf("multipart/signed Boundary nicht gefunden")
	}
	nlDash := append(append([]byte{}, nl...), dash...)
	for off := start; off <= len(body); {
		i := bytes.Index(body[off:], nlDash)
		if i < 0 {
			break
		}
		j := off + i
		after := j + len(nlDash)
		if after == len(body) || strings.IndexByte(" \t\r\n-", body[after]) >= 0 {
			if j <= start {
				return 0, 0, fmt.Errorf("multipart/signed Teil 1 leer")
			}
			return start, j, nil
		}
		off = after
	}
	return 0, 0, fmt.Errorf("zweiter Teil der Signatur fehlt")
}

func samePart(signed []byte, hdr textproto.Header, body []byte) bool {
	if !bytes.HasSuffix(signed, body) {
		return false
	}
	hdrBlock := signed[:len(signed)-len(body)]
	r := bytes.NewReader(hdrBlock)
	br := bufio.NewReader(r)
	h, err := textproto.ReadHeader(br)
	if err != nil || r.Len() != 0 || br.Buffered() != 0 {
		return false
	}
	a, b := h.Fields(), hdr.Fields()
	for {
		na, nb := a.Next(), b.Next()
		if na != nb {
			return false
		}
		if !na {
			return true
		}
		ra, _ := a.Raw()
		rb, _ := b.Raw()
		if !bytes.Equal(ra, rb) {
			return false
		}
	}
}

func skipLWSP(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	return b
}

// TransferDecode decodes a signature part body according to its Content-Transfer-Encoding
// (base64 or quoted-printable); other encodings are returned unchanged.
func TransferDecode(h textproto.Header, b []byte) ([]byte, error) {
	enc := strings.TrimSpace(h.Get("Content-Transfer-Encoding"))
	switch strings.ToLower(enc) {
	case "base64", "quoted-printable":
		var mh message.Header
		mh.Set("Content-Type", "application/octet-stream")
		mh.Set("Content-Transfer-Encoding", enc)
		e, err := message.New(mh, bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		return io.ReadAll(e.Body)
	}
	return b, nil
}
