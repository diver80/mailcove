package mailengine

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/diver80/mailcove/internal/config"
)

const (
	imapPoolPerAccount = 2 // idle connections kept per account
	imapPoolCheckAfter = 2 * time.Second
	imapPoolCheckWait  = 4 * time.Second
)

// imapPoolIdle is how long an unused connection stays open. It must stay below
// imapCommandReadTimeout, which ends a silent connection.
var imapPoolIdle = 60 * time.Second

// imapPool keeps signed-in connections open for a moment after use, so that archiving ten mails or
// opening one after the other signs in once. The connections that wait for new mail (IDLE) are not
// part of it.
type imapPool struct {
	mu     sync.Mutex
	idle   []idleIMAP // the latest last
	lent   map[*imapclient.Client]imapPoolKey
	closed bool
	paused bool // keep none open: offline, or a phone app in the background
}

// imapPoolKey is what a connection was opened with: a changed account or password gets a new one.
type imapPoolKey struct{ account, login string }

type idleIMAP struct {
	c     *imapclient.Client
	key   imapPoolKey
	since time.Time // wall clock: the monotonic one stands still while the computer sleeps
}

func imapKeyOf(acc config.DirectAccount, password string) imapPoolKey {
	if strings.EqualFold(strings.TrimSpace(acc.AuthType), "xoauth2") {
		password = "" // a token that changes every hour; the connection outlives it
	}
	login := fmt.Sprintf("%q", []string{acc.IMAPHost, fmt.Sprint(acc.IMAPPort), acc.IMAPTLS, acc.AuthType,
		acc.EffectiveUsername(), strings.Join(acc.TrustedCertFingerprints, ","), password})
	return imapPoolKey{acc.ID, fmt.Sprintf("%x", sha256.Sum256([]byte(login)))}
}

// borrowIMAP returns a signed-in connection for acc, a kept one if there is one that still answers.
// Any folder may be selected on it. Give it back with returnIMAP.
func (e *Engine) borrowIMAP(ctx context.Context, acc config.DirectAccount, password string) (*imapclient.Client, error) {
	key := imapKeyOf(acc, password)
	for {
		it, ok := e.imapPool.take(key)
		if !ok {
			break
		}
		if usableIMAP(ctx, it) {
			return it.c, nil
		}
		if time.Now().Round(0).Sub(it.since) >= imapPoolCheckAfter {
			e.imapPool.drop(acc.ID) // the others are no better
		}
		e.imapPool.forget(it.c)
		go func() { _ = it.c.Close() }()
	}
	c, err := dialIMAP(ctx, acc, password, nil)
	if err != nil {
		return nil, err
	}
	e.imapPool.lend(c, key)
	return c, nil
}

// returnIMAP gives back a connection of borrowIMAP. ctx is the one it was used with: when that is
// over, a command may have been cut off, so the connection is closed.
func (e *Engine) returnIMAP(ctx context.Context, c *imapclient.Client) {
	if ctx.Err() != nil || !e.imapPool.keep(c) {
		e.imapPool.forget(c)
		_ = c.Close()
	}
}

func aliveIMAP(c *imapclient.Client) bool {
	select {
	case <-c.Closed():
		return false
	default:
		return c.State() != imap.ConnStateLogout // set a moment earlier
	}
}

// usableIMAP reports whether a kept connection still works. After a while unused it asks the
// server, as a network that went away does not say so.
func usableIMAP(ctx context.Context, it idleIMAP) bool {
	if !aliveIMAP(it.c) {
		return false
	}
	unused := time.Now().Round(0).Sub(it.since)
	if unused < 0 || unused > imapPoolIdle {
		return false
	}
	if unused < imapPoolCheckAfter {
		return true
	}
	answer := make(chan error, 1)
	go func() { answer <- it.c.Noop().Wait() }()
	wait := time.NewTimer(imapPoolCheckWait)
	defer wait.Stop()
	select {
	case err := <-answer:
		return err == nil
	case <-wait.C:
	case <-ctx.Done():
	}
	return false
}

func (p *imapPool) take(key imapPoolKey) (idleIMAP, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.idle) - 1; i >= 0; i-- {
		if it := p.idle[i]; it.key == key {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			p.lendLocked(it.c, key)
			return it, true
		}
	}
	return idleIMAP{}, false
}

func (p *imapPool) lend(c *imapclient.Client, key imapPoolKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lendLocked(c, key)
}

func (p *imapPool) lendLocked(c *imapclient.Client, key imapPoolKey) {
	if p.lent == nil {
		p.lent = map[*imapclient.Client]imapPoolKey{}
	}
	p.lent[c] = key
}

func (p *imapPool) forget(c *imapclient.Client) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.lent, c)
}

// keep stores c for the next use. false: it is of no more use, or there are enough.
func (p *imapPool) keep(c *imapclient.Client) bool {
	if !aliveIMAP(c) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key, ok := p.lent[c]
	if !ok || p.closed || p.paused {
		return false
	}
	n := 0
	for _, it := range p.idle {
		if it.key.account == key.account {
			n++
		}
	}
	if n >= imapPoolPerAccount {
		return false
	}
	delete(p.lent, c)
	since := time.Now().Round(0)
	p.idle = append(p.idle, idleIMAP{c, key, since})
	time.AfterFunc(imapPoolIdle, func() { p.expire(c, since) })
	return true
}

// expire closes c when it was not used since then.
func (p *imapPool) expire(c *imapclient.Client, since time.Time) {
	p.mu.Lock()
	found := false
	for i, it := range p.idle {
		if it.c == c && it.since.Equal(since) {
			p.idle = append(p.idle[:i], p.idle[i+1:]...)
			found = true
			break
		}
	}
	p.mu.Unlock()
	if !found {
		return
	}
	end := time.AfterFunc(imapPoolCheckWait, func() { _ = c.Close() })
	_ = c.Logout().Wait()
	end.Stop()
	_ = c.Close()
}

// setPaused closes all connections while the network is away or changes.
func (p *imapPool) setPaused(paused bool) {
	p.mu.Lock()
	p.paused = paused
	p.mu.Unlock()
	if paused {
		p.drop("")
	}
}

// close closes all connections for good.
func (p *imapPool) close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.drop("")
}

// drop closes the kept connections of an account ("": of all); lent ones close when they come back.
func (p *imapPool) drop(account string) {
	p.mu.Lock()
	var out []idleIMAP
	kept := p.idle[:0]
	for _, it := range p.idle {
		if account == "" || it.key.account == account {
			out = append(out, it)
		} else {
			kept = append(kept, it)
		}
	}
	p.idle = kept
	for c, key := range p.lent {
		if account == "" || key.account == account {
			delete(p.lent, c)
		}
	}
	p.mu.Unlock()
	for _, it := range out {
		go func() { _ = it.c.Close() }() // may wait for a network that is gone
	}
}
