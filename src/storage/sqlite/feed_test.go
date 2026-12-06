package sqlite

import (
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// Regression for greader subscription-list failure: a feed row with NULL
// description/link must not break ListFeeds (the row was silently dropped,
// leaving the client with an empty subscription list).
func TestListFeedsToleratesNullColumns(t *testing.T) {
	db, err := sql.Open("sqlite3_yarr", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`insert into feeds (title, feed_link) values ('t', 'f')`)
	if err != nil {
		t.Fatal(err)
	}

	s := &SQLiteStorage{db: db}
	feeds := s.ListFeeds()
	if len(feeds) != 1 {
		t.Fatalf("ListFeeds returned %d rows, want 1 (NULL columns must not drop rows)", len(feeds))
	}
	feed := s.GetFeed(feeds[0].Id)
	if feed == nil {
		t.Fatal("GetFeed failed on row with NULL description")
	}
}
