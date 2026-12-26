package copilot

import (
	"strings"
	"sync"

	"github.com/diver80/mailcove/internal/backend"
	"github.com/diver80/mailcove/internal/triage"
)

// Citations: every mail the model gets to see carries a number ("cite"), and the model puts that
// number behind what it takes from the mail, like [3]. The app opens the mail when it is clicked.
// The model never writes mail IDs, so a citation can only lead to a mail it was really given.

// MailRef is a mail an answer can cite as [N].
type MailRef struct {
	N       int
	ID      string
	Subject string
}

// mailRefs hands out the numbers of one run. Those of earlier turns stay, since the answers in the
// chat history use them.
type mailRefs struct {
	mu   sync.Mutex
	list []MailRef
	byID map[string]int
	sent int // how many of list the app knows
}

func newMailRefs(known []MailRef) *mailRefs {
	m := &mailRefs{list: append([]MailRef(nil), known...), byID: map[string]int{}, sent: len(known)}
	for _, r := range known {
		m.byID[r.ID] = r.N
	}
	return m
}

// cite returns the mail's number (0 = none: without m or an ID).
func (m *mailRefs) cite(id, subject string) int {
	if m == nil || strings.TrimSpace(id) == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.byID[id]; n > 0 {
		return n
	}
	n := 1
	if len(m.list) > 0 {
		n = m.list[len(m.list)-1].N + 1
	}
	m.list = append(m.list, MailRef{N: n, ID: id, Subject: TruncateRunes(strings.TrimSpace(subject), 160)})
	m.byID[id] = n
	return n
}

// fresh returns the refs added since the last call.
func (m *mailRefs) fresh() []MailRef {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := append([]MailRef(nil), m.list[m.sent:]...)
	m.sent = len(m.list)
	return out
}

type citedHeader struct {
	Cite int `json:"cite,omitempty"`
	backend.MessageHeader
}

type citedDetail struct {
	Cite int `json:"cite,omitempty"`
	backend.MessageDetail
}

type citedInput struct {
	Cite int `json:"cite,omitempty"`
	triage.MessageInput
}

type citedPage struct {
	Messages   []citedHeader `json:"messages"`
	Total      int           `json:"total"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

func (m *mailRefs) headers(in []backend.MessageHeader) []citedHeader {
	out := make([]citedHeader, len(in))
	for i, h := range in {
		out[i] = citedHeader{m.cite(h.ID, h.Subject), h}
	}
	return out
}

func (m *mailRefs) detail(d backend.MessageDetail) citedDetail {
	return citedDetail{m.cite(d.ID, d.Subject), d}
}

func (m *mailRefs) thread(in []triage.MessageInput) []citedInput {
	out := make([]citedInput, len(in))
	for i, h := range in {
		out[i] = citedInput{m.cite(h.ID, h.Subject), h}
	}
	return out
}

func (m *mailRefs) triage(summary map[string]any) map[string]any {
	if cards, ok := summary["newest"].([]triageCard); ok {
		for i := range cards {
			cards[i].Cite = m.cite(cards[i].ID, cards[i].Subject)
		}
	}
	return summary
}
