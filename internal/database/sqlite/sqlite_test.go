package sqlite

import (
	"net/url"
	"slices"
	"testing"
)

func TestBusyTimeoutBeforeJournalMode(t *testing.T) {
	dsn := normalizeDSN("db?_journal_mode=WAL&_busy_timeout=10000&_synchronous=NORMAL&_txlock=immediate")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	want := []string{"busy_timeout(10000)", "journal_mode(WAL)", "synchronous(NORMAL)"}
	if !slices.Equal(q["_pragma"], want) || q.Get("_txlock") != "immediate" {
		t.Fatalf("unexpected connection options: %v", q)
	}
}
