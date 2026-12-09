package mailengine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestListSubscriptionsUsesPartialIndex(t *testing.T) {
	st, err := OpenStore(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, acc := range []string{"", "acc1"} {
		q, args := subscriptionsQuery(acc)
		rows, err := st.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		joined := strings.Join(plan, " | ")
		if !strings.Contains(joined, "idx_messages_unsub") || strings.Contains(joined, "SCAN m ") && !strings.Contains(joined, "USING INDEX") {
			t.Fatalf("account %q: subscriptions query should use idx_messages_unsub, plan: %s", acc, joined)
		}
	}
	if _, err := st.ListSubscriptions(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}
