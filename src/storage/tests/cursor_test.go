package tests

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

func cursorTestSetup(db storage.Storage) {
	feed := db.CreateFeed(model.CreateFeedParams{Title: "cursor", FeedLink: "http://test.com/cursor.xml"})
	now := time.Now()
	items := make([]model.Item, 0, 5)
	for i := 0; i < 5; i++ {
		items = append(items, model.Item{
			GUID:   fmt.Sprintf("item%d", i),
			FeedId: feed.Id,
			Title:  fmt.Sprintf("title%d", i),
			Date:   now.Add(time.Duration(i) * time.Hour),
			Status: model.UNREAD,
		})
	}
	db.CreateItems(items)
}

func TestListItemsCursorPagination(t *testing.T) {
	dbtest(t, func(t *testing.T, db storage.Storage) {
		cursorTestSetup(db)

		seen := make([]int64, 0)
		cursor := ""
		pages := 0
		for {
			items, next, err := db.ListItemsCursor(model.ItemFilter{}, 2, false, true, cursor)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, item := range items {
				seen = append(seen, item.Id)
			}
			if next == "" {
				break
			}
			cursor = next
			pages++
			if pages > 10 {
				t.Fatal("cursor pagination did not terminate")
			}
		}

		// no loss, no duplicates: 5 items collected across pages
		if len(seen) != 5 {
			t.Fatalf("expected 5 items total, got %d (%v)", len(seen), seen)
		}
		// strictly descending ids: newest-first ordering preserved across pages
		for i := 1; i < len(seen); i++ {
			if seen[i-1] <= seen[i] {
				t.Errorf("ordering broken at %d: %v", i, seen)
			}
		}
	})
}

func TestListItemsCursorExhausted(t *testing.T) {
	dbtest(t, func(t *testing.T, db storage.Storage) {
		cursorTestSetup(db)

		items, next, err := db.ListItemsCursor(model.ItemFilter{}, 10, false, true, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if next != "" {
			t.Errorf("expected empty cursor on last page, got %q", next)
		}
		if len(items) != 5 {
			t.Errorf("expected all 5 items, got %d", len(items))
		}

		// a next-page cursor past the end yields no rows and empty cursor
		first, next, err := db.ListItemsCursor(model.ItemFilter{}, 5, false, true, "")
		if err != nil || next != "" {
			t.Fatalf("unexpected: %v %q", err, next)
		}
		last := first[len(first)-1]
		beyond := model.EncodeCursor(last.Id)
		items, next, err = db.ListItemsCursor(model.ItemFilter{}, 5, false, true, beyond)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(items) != 0 || next != "" {
			t.Errorf("expected empty page beyond end, got %d items cursor %q", len(items), next)
		}
	})
}

func TestListItemsCursorInvalid(t *testing.T) {
	dbtest(t, func(t *testing.T, db storage.Storage) {
		cursorTestSetup(db)
		for _, bad := range []string{"!!!", "not-a-cursor", "aGVoCg=="} {
			if _, _, err := db.ListItemsCursor(model.ItemFilter{}, 2, false, true, bad); err == nil {
				t.Errorf("expected error for cursor %q", bad)
			}
		}
	})
}

func TestListItemsCursorByFolder(t *testing.T) {
	dbtest(t, func(t *testing.T, db storage.Storage) {
		cursorTestSetup(db)
		scope := testItemsSetup(db)
		filter := model.ItemFilter{FolderID: &scope.folder1.Id}
		_, next, err := db.ListItemsCursor(filter, 3, false, true, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if next == "" {
			t.Fatalf("expected a next cursor with limit < item count")
		}
		page2, _, err := db.ListItemsCursor(filter, 3, false, true, next)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, item := range page2 {
			if item.FeedId != scope.feed11.Id && item.FeedId != scope.feed12.Id {
				t.Errorf("item %d outside folder1 feeds: feed_id=%d", item.Id, item.FeedId)
			}
		}
	})
}

func TestListItemsByIDs(t *testing.T) {
	dbtest(t, func(t *testing.T, db storage.Storage) {
		cursorTestSetup(db)
		all := db.ListItems(model.ItemFilter{}, 10, false, true)
		if len(all) < 2 {
			t.Fatalf("expected seeded items, got %d", len(all))
		}
		ids := []int64{all[0].Id, all[1].Id}
		got := db.ListItemsByIDs(ids)
		if len(got) != 2 {
			t.Fatalf("expected 2 items, got %d", len(got))
		}
		wantIDs := []int64{ids[0], ids[1]}
		haveIDs := []int64{got[0].Id, got[1].Id}
		if !reflect.DeepEqual(wantIDs, haveIDs) {
			t.Errorf("expected %v, got %v", wantIDs, haveIDs)
		}
	})
}
