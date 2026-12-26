package copilot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/diver80/mailcove/internal/backend"
)

func TestMailRefsKeepTheirNumbers(t *testing.T) {
	m := newMailRefs([]MailRef{{N: 1, ID: "a"}, {N: 4, ID: "b"}})
	out, err := json.Marshal(m.headers([]backend.MessageHeader{{ID: "b", Subject: "B"}, {ID: "c", Subject: "C"}, {}}))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out); !strings.Contains(s, `{"cite":4,"id":"b"`) || !strings.Contains(s, `{"cite":5,"id":"c"`) || strings.Count(s, "cite") != 2 {
		t.Fatalf("%s", s)
	}
	if f := m.fresh(); len(f) != 1 || f[0] != (MailRef{N: 5, ID: "c", Subject: "C"}) {
		t.Fatalf("fresh = %+v", f)
	}
	if len(m.fresh()) != 0 {
		t.Fatal("told twice")
	}
	var none *mailRefs
	if none.cite("a", "") != 0 {
		t.Fatal("nil refs cite nothing")
	}
}
