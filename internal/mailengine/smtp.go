package mailengine

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"github.com/diver80/mailcove/internal/config"
)

var (
	smtpConnectTimeout    = 20 * time.Second
	smtpCommandTimeout    = 30 * time.Second
	smtpDataMinTimeout    = 60 * time.Second
	smtpDataMaxTimeout    = 15 * time.Minute
	smtpDataBytesPerSec   = 50 * 1024 // ~50 KB/s conservative slow-uplink budget
	smtpSubmissionTimeout = 60 * time.Second
)

// SMTPOutcomeUnknownError marks an SMTP error that happened after the server
// accepted the DATA command (during body upload or while awaiting the final
// post-dot reply). Automatically retrying could produce duplicate deliveries.
type SMTPOutcomeUnknownError struct {
	Err error
}

func (e *SMTPOutcomeUnknownError) Error() string {
	if e == nil {
		return "outcome_unknown: SMTP Versandstatus unklar"
	}
	return fmt.Sprintf("outcome_unknown: SMTP Versandstatus unklar (Übertragung unterbrochen): %v", e.Err)
}

func (e *SMTPOutcomeUnknownError) Unwrap() error { return e.Err }

// IsSMTPOutcomeUnknown reports whether err is a DATA-phase ambiguity error that
// must never be auto-retried.
func IsSMTPOutcomeUnknown(err error) bool {
	var u *SMTPOutcomeUnknownError
	return errors.As(err, &u)
}

func smtpPhaseDeadline(ctx context.Context, dur time.Duration) time.Time {
	d := time.Now().Add(dur)
	if ctx != nil {
		if cd, ok := ctx.Deadline(); ok && cd.Before(d) {
			return cd
		}
	}
	return d
}

// smtpDataTimeout scales the DATA upload deadline by message size so large
// attachments on slow uplinks do not time out prematurely.
func smtpDataTimeout(rawLen int) time.Duration {
	dur := smtpDataMinTimeout
	if rawLen > 0 && smtpDataBytesPerSec > 0 {
		extra := time.Duration(int64(rawLen)/int64(smtpDataBytesPerSec)) * time.Second
		dur += extra
	}
	if dur < smtpDataMinTimeout {
		return smtpDataMinTimeout
	}
	if dur > smtpDataMaxTimeout {
		return smtpDataMaxTimeout
	}
	return dur
}

func dialSMTP(ctx context.Context, acc config.DirectAccount, password string) (*smtp.Client, net.Conn, error) {
	return dialSMTPInspect(ctx, acc, password, nil)
}

func dialSMTPInspect(ctx context.Context, acc config.DirectAccount, password string, capture *UntrustedCertInfo) (*smtp.Client, net.Conn, error) {
	started := time.Now()
	host := strings.TrimSpace(acc.SMTPHost)
	if host == "" {
		return nil, nil, fmt.Errorf("SMTP-Host ist nicht konfiguriert")
	}
	port := acc.SMTPPort
	if port <= 0 {
		port = 465
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	tlsCfg := buildAccountTLSConfig(host, port, "SMTP", acc.TrustedCertFingerprints, capture)
	dialer := &net.Dialer{Timeout: smtpConnectTimeout}
	user := acc.EffectiveUsername()
	mode := strings.ToLower(strings.TrimSpace(acc.SMTPTLS))
	if mode == "" {
		mode = "tls"
	}
	authMode := strings.TrimSpace(acc.AuthType)
	if authMode == "" {
		authMode = "password"
	}
	logAccountDiag("SMTP", "dial host=%s tls=%s user=%s auth=%s pw=(%s)", addr, mode, user, authMode, PasswordMeta(password))

	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		logAccountDiag("SMTP", "dial_err host=%s dur=%s err=%s", addr, time.Since(started).Round(time.Millisecond), SanitizeDiagErr(err))
		return nil, nil, fmt.Errorf("SMTP Verbindung zu %s fehlgeschlagen: %w", addr, err)
	}
	_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpConnectTimeout+smtpCommandTimeout))
	stopDialWatch := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stopDialWatch()

	var c *smtp.Client
	switch {
	case mode == "plain" && isLoopbackHost(host):
		c = smtp.NewClient(rawConn)
	case mode == "starttls":
		c, err = smtp.NewClientStartTLS(rawConn, tlsCfg)
		if err != nil {
			_ = rawConn.Close()
			logAccountDiag("SMTP", "starttls_err host=%s dur=%s err=%s", addr, time.Since(started).Round(time.Millisecond), SanitizeDiagErr(err))
			return nil, nil, fmt.Errorf("SMTP STARTTLS zu %s fehlgeschlagen: %w", addr, err)
		}
	default:
		tlsConn := tls.Client(rawConn, tlsCfg)
		if err = tlsConn.HandshakeContext(ctx); err != nil {
			_ = rawConn.Close()
			logAccountDiag("SMTP", "tls_err host=%s dur=%s err=%s", addr, time.Since(started).Round(time.Millisecond), SanitizeDiagErr(err))
			return nil, nil, fmt.Errorf("SMTP TLS zu %s fehlgeschlagen: %w", addr, err)
		}
		c = smtp.NewClient(tlsConn)
	}
	c.CommandTimeout = smtpCommandTimeout
	c.SubmissionTimeout = smtpSubmissionTimeout

	// Greet the server now (STARTTLS already did). go-smtp's Extension() hides a failed greeting
	// as "no such extension", which would turn a dropped connection into the permanent-looking
	// "server does not support AUTH" and keep the mail out of the outbox retry queue.
	if mode != "starttls" {
		_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpCommandTimeout))
		if err := c.Hello("localhost"); err != nil {
			_ = c.Close()
			logAccountDiag("SMTP", "greeting_err host=%s dur=%s err=%s", addr, time.Since(started).Round(time.Millisecond), SanitizeDiagErr(err))
			return nil, nil, fmt.Errorf("SMTP Begrüßung von %s fehlgeschlagen: %w", addr, err)
		}
	}

	if password != "" {
		_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpCommandTimeout))
		ok, mechs := c.Extension("AUTH")
		logAccountDiag("SMTP", "connected host=%s dur=%s auth_ext=%v mechs=%q", addr, time.Since(started).Round(time.Millisecond), ok, strings.TrimSpace(mechs))
		if !ok {
			_ = c.Close()
			return nil, nil, fmt.Errorf("SMTP Server %s unterstützt kein AUTH", addr)
		}
		if strings.EqualFold(authMode, "xoauth2") {
			if err := c.Auth(NewXOAUTH2Client(user, password)); err != nil {
				_ = c.Close()
				logAccountDiag("SMTP", "auth_err host=%s user=%s mech=XOAUTH2 err=%s", addr, user, SanitizeDiagErr(err))
				return nil, nil, fmt.Errorf("SMTP XOAUTH2 Anmeldung fehlgeschlagen (%s): %w", user, err)
			}
			logAccountDiag("SMTP", "auth_ok host=%s user=%s mech=XOAUTH2", addr, user)
			return c, rawConn, nil
		}
		upperMechs := strings.ToUpper(mechs)
		useLoginFirst := strings.Contains(upperMechs, "LOGIN") && !strings.Contains(upperMechs, "PLAIN")
		firstMech := "PLAIN"
		var auth sasl.Client
		if useLoginFirst {
			firstMech = "LOGIN"
			auth = sasl.NewLoginClient(user, password)
		} else {
			auth = sasl.NewPlainClient("", user, password)
		}
		if err := c.Auth(auth); err != nil {
			logAccountDiag("SMTP", "auth_err host=%s user=%s mech=%s err=%s", addr, user, firstMech, SanitizeDiagErr(err))
			// Retry with LOGIN only when PLAIN was attempted first and LOGIN is advertised.
			if !useLoginFirst && strings.Contains(upperMechs, "LOGIN") {
				if lerr := c.Auth(sasl.NewLoginClient(user, password)); lerr == nil {
					logAccountDiag("SMTP", "auth_ok host=%s user=%s mech=LOGIN_FALLBACK", addr, user)
					return c, rawConn, nil
				} else {
					logAccountDiag("SMTP", "auth_err host=%s user=%s mech=LOGIN_FALLBACK err=%s", addr, user, SanitizeDiagErr(lerr))
				}
			}
			if composed := nfcPassword(password); composed != "" {
				mech := firstMech + "_NFC"
				var nauth sasl.Client = sasl.NewPlainClient("", user, composed)
				if useLoginFirst {
					nauth = sasl.NewLoginClient(user, composed)
				}
				if nerr := c.Auth(nauth); nerr == nil {
					logAccountDiag("SMTP", "auth_ok host=%s user=%s mech=%s", addr, user, mech)
					return c, rawConn, nil
				} else {
					logAccountDiag("SMTP", "auth_err host=%s user=%s mech=%s err=%s", addr, user, mech, SanitizeDiagErr(nerr))
				}
			}
			_ = c.Close()
			return nil, nil, fmt.Errorf("SMTP Anmeldung fehlgeschlagen (%s): %w", user, err)
		}
		logAccountDiag("SMTP", "auth_ok host=%s user=%s mech=%s", addr, user, firstMech)
	}
	return c, rawConn, nil
}

// TestSMTPConnection verifies SMTP TLS + authentication without sending any email.
func TestSMTPConnection(ctx context.Context, acc config.DirectAccount, password string) error {
	_, err := testSMTPConnectionInspect(ctx, acc, password)
	return err
}

func testSMTPConnectionInspect(ctx context.Context, acc config.DirectAccount, password string) (*UntrustedCertInfo, error) {
	var captured UntrustedCertInfo
	c, rawConn, err := dialSMTPInspect(ctx, acc, password, &captured)
	if err != nil {
		if captured.Fingerprint != "" {
			cp := captured
			return &cp, err
		}
		return nil, err
	}
	stopWatch := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer func() {
		stopWatch()
		_ = c.Close()
	}()
	_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, 10*time.Second))
	return nil, c.Quit()
}

func validateSMTPEnvelopeAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00 \t") {
		return "", fmt.Errorf("ungültige E-Mail-Adresse: %q", raw)
	}
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address == "" || strings.ContainsAny(a.Address, "\r\n\x00 \t") {
		return "", fmt.Errorf("ungültige E-Mail-Adresse: %q", raw)
	}
	return a.Address, nil
}

// SendSMTP transmits a pre-built RFC 5322 email via the account's SMTP server.
func SendSMTP(ctx context.Context, acc config.DirectAccount, password string, fromEmail string, recipients []string, raw []byte) error {
	cleanFrom, err := validateSMTPEnvelopeAddr(fromEmail)
	if err != nil {
		return fmt.Errorf("invalid_argument: Absender %w", err)
	}
	cleanRcpts := make([]string, 0, len(recipients))
	for _, r := range recipients {
		addr, verr := validateSMTPEnvelopeAddr(r)
		if verr != nil {
			return fmt.Errorf("invalid_argument: Empfänger %w", verr)
		}
		cleanRcpts = append(cleanRcpts, addr)
	}
	if len(cleanRcpts) == 0 {
		return fmt.Errorf("invalid_argument: keine Empfänger angegeben")
	}
	c, rawConn, err := dialSMTP(ctx, acc, password)
	if err != nil {
		return err
	}
	stopWatch := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer func() {
		stopWatch()
		_ = c.Close()
	}()

	// Phase 1: Envelope commands (MAIL FROM, RCPT TO, DATA initiation).
	_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpCommandTimeout))
	if err := c.Mail(cleanFrom, nil); err != nil {
		return fmt.Errorf("SMTP MAIL FROM fehlgeschlagen: %w", err)
	}
	for _, rcpt := range cleanRcpts {
		if err := c.Rcpt(rcpt, nil); err != nil {
			return fmt.Errorf("SMTP RCPT TO fehlgeschlagen: %w", err)
		}
	}
	wc, err := c.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA fehlgeschlagen: %w", err)
	}

	// Phase 2: Message body upload scaled by message size.
	_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpDataTimeout(len(raw))))
	if _, err := io.Copy(wc, bytes.NewReader(raw)); err != nil {
		var smtpErr *smtp.SMTPError
		if errors.As(err, &smtpErr) {
			return fmt.Errorf("SMTP Versand fehlgeschlagen: %w", err)
		}
		// The terminating "." is only sent by wc.Close(): a server cannot have accepted a
		// message whose body upload broke off, so this is a plain (retryable) failure, not an
		// unknown outcome.
		return fmt.Errorf("SMTP Versand abgebrochen, Nachricht nicht übertragen: %w", err)
	}

	// Phase 3: Final dot + server acceptance reply.
	// Once entering final-dot submission, avoid slamming the socket closed immediately on
	// ctx cancellation: cap the deadline to a short grace window so an already-arriving
	// 250 OK completes cleanly instead of turning into outcome_unknown.
	stopWatch()
	_ = rawConn.SetDeadline(smtpPhaseDeadline(ctx, smtpSubmissionTimeout))
	stopSubWatch := context.AfterFunc(ctx, func() {
		grace := min(smtpSubmissionTimeout, 5*time.Second)
		_ = rawConn.SetDeadline(time.Now().Add(grace))
	})
	defer stopSubWatch()
	if err := wc.Close(); err != nil {
		var smtpErr *smtp.SMTPError
		if errors.As(err, &smtpErr) {
			return fmt.Errorf("SMTP Versand fehlgeschlagen: %w", err)
		}
		return &SMTPOutcomeUnknownError{Err: err}
	}

	_ = rawConn.SetDeadline(time.Now().Add(5 * time.Second))
	_ = c.Quit()
	return nil
}
