package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

func newStarred() *model.ItemStatus {
	status := model.STARRED
	return &status
}

func greaderTestServer(t *testing.T) (*Server, storage.Storage) {
	t.Helper()
	server := testServer()
	db := server.Storage.(*localStorage).storage
	server.Auth = NewLocalAuthProvider("u", "p", "")
	return server, db
}

func greaderLogin(t *testing.T, server *Server) string {
	t.Helper()
	form := url.Values{"Email": {"u"}, "Passwd": {"p"}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/greader/accounts/ClientLogin", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	for _, line := range strings.Split(recorder.Body.String(), "\n") {
		if strings.HasPrefix(line, "Auth=") {
			return strings.TrimPrefix(line, "Auth=")
		}
	}
	t.Fatalf("no Auth in response: %q", recorder.Body.String())
	return ""
}

func TestGreaderClientLoginSuccess(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	if !strings.Contains(auth, ".") {
		t.Fatalf("malformed token %q", auth)
	}
}

func TestGreaderClientLoginBadCredentials(t *testing.T) {
	server, _ := greaderTestServer(t)
	form := url.Values{"Email": {"u"}, "Passwd": {"wrong"}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/greader/accounts/ClientLogin", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("got status %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "Error=BadAuthentication") {
		t.Errorf("unexpected body %q", recorder.Body.String())
	}
}

func greaderGet(t *testing.T, server *Server, path, auth string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("GET", path, nil)
	if auth != "" {
		request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestGreaderTokenRequiresAuth(t *testing.T) {
	server, _ := greaderTestServer(t)
	if recorder := greaderGet(t, server, "/greader/reader/api/0/token", ""); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("got status %d", recorder.Code)
	}
}

func TestGreaderTokenRoundtrip(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/token", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	tok := strings.TrimSpace(recorder.Body.String())
	if !greaderVerifyToken(server.greaderSecret(nil), "t", tok) {
		t.Errorf("issued token failed verification: %q", tok)
	}
}

func TestGreaderSubscriptionList(t *testing.T) {
	server, db := greaderTestServer(t)
	folder := db.CreateFolder("news")
	db.CreateFeed(model.CreateFeedParams{Title: "example", Link: "https://example.com", FeedLink: "https://example.com/feed", FolderID: &folder.Id})

	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/subscription/list", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{`"id":"feed/`, `"title":"example"`, `"user/-/label/news"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %s: %s", want, body)
		}
	}
}

func TestGreaderTagList(t *testing.T) {
	server, db := greaderTestServer(t)
	db.CreateFolder("news")
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/tag/list", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{"user/-/state/com.google/starred", "user/-/label/news"} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %s: %s", want, body)
		}
	}
}

func TestGreaderAuthRejectsForgedToken(t *testing.T) {
	server, _ := greaderTestServer(t)
	forged := "t:9999999999.deadbeef"
	for _, path := range []string{"/greader/reader/api/0/token", "/greader/reader/api/0/subscription/list", "/greader/reader/api/0/tag/list"} {
		if recorder := greaderGet(t, server, path, forged); recorder.Code != http.StatusUnauthorized {
			t.Errorf("%s: forged token got status %d", path, recorder.Code)
		}
	}
}

func greaderCursorTestSeed(t *testing.T, server *Server) {
	t.Helper()
	db := server.Storage.(*localStorage).storage
	folder := db.CreateFolder("news")
	now := time.Now()
	for i := 0; i < 3; i++ {
		db.CreateFeed(model.CreateFeedParams{
			Title:    fmt.Sprintf("feed%d", i),
			FeedLink: fmt.Sprintf("http://test.com/feed%d.xml", i),
			FolderID: &folder.Id,
		})
	}
	items := make([]model.Item, 0, 6)
	feeds := db.ListFeeds()
	for i := 0; i < 6; i++ {
		feed := feeds[i%len(feeds)]
		items = append(items, model.Item{
			GUID:    fmt.Sprintf("item%d", i),
			FeedId:  feed.Id,
			Title:   fmt.Sprintf("title%d", i),
			Link:    fmt.Sprintf("http://test.com/%d", i),
			Date:    now.Add(time.Duration(i) * time.Hour),
			Status:  model.UNREAD,
			Content: fmt.Sprintf("<p>content %d</p>", i),
		})
	}
	db.CreateItems(items)
}

func TestGreaderUnreadCount(t *testing.T) {
	server, _ := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/unread-count", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	body := recorder.Body.String()
	for _, want := range []string{`"id":"user/-/state/com.google/reading-list","count":6`, `"id":"feed/`, `"newestItemTimestampUsec":"`} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %s: %s", want, body)
		}
	}
	var resp struct {
		NewestItemTimestampUsec string `json:"newestItemTimestampUsec"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	ts, err := strconv.ParseInt(resp.NewestItemTimestampUsec, 10, 64)
	if err != nil || ts <= 0 {
		t.Errorf("bad newestItemTimestampUsec %q: %v", resp.NewestItemTimestampUsec, err)
	}
}

func TestGreaderUnreadCountNoUnreadTimestamp(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/unread-count", auth)
	var resp struct {
		NewestItemTimestampUsec string `json:"newestItemTimestampUsec"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if resp.NewestItemTimestampUsec != "0" {
		t.Errorf("no unread items should report \"0\", got %q", resp.NewestItemTimestampUsec)
	}
}

func TestGreaderStreamItemsIDsPagination(t *testing.T) {
	server, _ := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)

	var seen []string
	cursor := ""
	pages := 0
	for {
		u := "/greader/reader/api/0/stream/items/ids?n=4"
		if cursor != "" {
			u += "&c=" + url.QueryEscape(cursor)
		}
		recorder := greaderGet(t, server, u, auth)
		if recorder.Code != http.StatusOK {
			t.Fatalf("got status %d", recorder.Code)
		}
		var resp struct {
			ItemRefs []struct {
				ID              string   `json:"id"`
				DirectStreamIDs []string `json:"directStreamIds"`
				TimestampUsec   string   `json:"timestampUsec"`
			} `json:"itemRefs"`
			Continuation string `json:"continuation"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
			t.Fatalf("bad json: %v", err)
		}
		for _, ref := range resp.ItemRefs {
			seen = append(seen, ref.ID)
			if len(ref.DirectStreamIDs) == 0 || !strings.HasPrefix(ref.DirectStreamIDs[0], "feed/") {
				t.Errorf("item %s missing directStreamIds: %v", ref.ID, ref.DirectStreamIDs)
			}
			if ts, err := strconv.ParseInt(ref.TimestampUsec, 10, 64); err != nil || ts <= 0 {
				t.Errorf("item %s bad timestampUsec %q: %v", ref.ID, ref.TimestampUsec, err)
			}
		}
		if resp.Continuation == "" {
			break
		}
		cursor = resp.Continuation
		pages++
		if pages > 10 {
			t.Fatal("pagination did not terminate")
		}
	}

	if len(seen) != 6 {
		t.Fatalf("expected 6 items across pages, got %d (%v)", len(seen), seen)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] == seen[i-1] {
			t.Errorf("item %q repeated across pages", seen[i])
		}
	}
}

func TestGreaderStreamItemsIDsStarredStream(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	items := db.ListItems(model.ItemFilter{}, 10, false, true)
	db.UpdateItem(items[0].Id, model.UpdateItemParams{Status: newStarred()})

	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/items/ids?s=user/-/state/com.google/starred", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), fmt.Sprintf(`"id":"%d"`, items[0].Id)) {
		t.Errorf("starred item missing: %s", recorder.Body.String())
	}
}

func TestGreaderStreamItemsIDsUnsupportedStream(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/items/ids?s=feed/abc", auth)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("got status %d", recorder.Code)
	}
}

func TestGreaderStreamItemsContents(t *testing.T) {
	server, _ := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)

	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/items/ids?n=2", auth)
	body := recorder.Body.String()
	ids := strings.Split(body[strings.Index(body, "["):], `"id":"`)[1:]
	first := strings.SplitN(ids[0], `"`, 2)[0]

	request := httptest.NewRequest("GET", "/greader/reader/api/0/stream/items/contents?i="+first, nil)
	request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	recorder = httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	for _, want := range []string{"tag:google.com,2005:reader/item/", `"title":"`, `"published":`} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Errorf("body missing %s: %s", want, recorder.Body.String())
		}
	}
}

func TestGreaderStreamItemsContentsOverLimit(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	query := "?i=" + strings.Repeat("1&i=", 501) + "1"
	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/items/contents"+query, auth)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("got status %d", recorder.Code)
	}
}

// greaderActionToken fetches an Action Token T for the session.
func greaderActionToken(t *testing.T, server *Server, auth string) string {
	t.Helper()
	recorder := greaderGet(t, server, "/greader/reader/api/0/token", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("token endpoint got status %d", recorder.Code)
	}
	return strings.TrimSpace(recorder.Body.String())
}

func greaderPost(t *testing.T, server *Server, auth, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if auth != "" {
		request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	}
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestGreaderEditTagMarkReadAndStar(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	token := greaderActionToken(t, server, auth)
	items := db.ListItems(model.ItemFilter{}, 10, false, true)

	form := url.Values{
		"i": {fmt.Sprintf("%d", items[0].Id), fmt.Sprintf("%d", items[1].Id)},
		"a": {"com.google/read"},
		"T": {token},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if got := db.GetItem(items[0].Id).Status; got != model.READ {
		t.Errorf("item0 status = %v, want read", got)
	}
	if got := db.GetItem(items[1].Id).Status; got != model.READ {
		t.Errorf("item1 status = %v, want read", got)
	}

	// star one of them
	form = url.Values{
		"i": {fmt.Sprintf("%d", items[0].Id)},
		"a": {"com.google/starred"},
		"T": {token},
	}
	greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if got := db.GetItem(items[0].Id).Status; got != model.STARRED {
		t.Errorf("item0 status = %v, want starred", got)
	}

	// unstar → falls back to unread (lossy single-enum, §3.3)
	form = url.Values{
		"i": {fmt.Sprintf("%d", items[0].Id)},
		"r": {"com.google/starred"},
		"T": {token},
	}
	greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if got := db.GetItem(items[0].Id).Status; got != model.UNREAD {
		t.Errorf("item0 status = %v, want unread", got)
	}
}

func TestGreaderEditTagComboOrder(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	token := greaderActionToken(t, server, auth)
	item := db.ListItems(model.ItemFilter{}, 1, true, true)[0] // newest, unread

	// r=read + a=starred in one request: final state must be starred
	form := url.Values{
		"i": {fmt.Sprintf("%d", item.Id)},
		"a": {"com.google/starred"},
		"r": {"com.google/read"},
		"T": {token},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if got := db.GetItem(item.Id).Status; got != model.STARRED {
		t.Errorf("item status = %v, want starred", got)
	}
}

func TestGreaderEditTagSkipsUnknownItemsAndTags(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	token := greaderActionToken(t, server, auth)
	items := db.ListItems(model.ItemFilter{}, 10, false, true)

	form := url.Values{
		"i": {"999999", fmt.Sprintf("%d", items[0].Id)},
		"a": {"com.google/read", "com.google/bogus-tag"},
		"T": {token},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if got := db.GetItem(items[0].Id).Status; got != model.READ {
		t.Errorf("item0 status = %v, want read (unknown tag skipped)", got)
	}
}

func TestGreaderEditTokenSemantics(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	item := db.ListItems(model.ItemFilter{}, 1, true, false)[0]

	form := url.Values{
		"i": {fmt.Sprintf("%d", item.Id)},
		"a": {"com.google/read"},
		"T": {"t:1.deadbeef"},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "XSRF") {
		t.Errorf("expected XSRF body for invalid T, got %q", recorder.Body.String())
	}
	if got := db.GetItem(item.Id).Status; got != model.UNREAD {
		t.Errorf("invalid T must not change status, got %v", got)
	}

	// missing T is accepted: Fluent Reader only sends the Authorization header
	form = url.Values{"i": {fmt.Sprintf("%d", item.Id)}, "a": {"com.google/read"}}
	recorder = greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"ok":true`) {
		t.Fatalf("missing T should succeed, got %d %q", recorder.Code, recorder.Body.String())
	}
	if got := db.GetItem(item.Id).Status; got != model.READ {
		t.Errorf("missing T should still mark read, got %v", got)
	}
}

// Agr Reader caches the action token T forever and never refetches /token;
// an expired-but-validly-signed T must still be accepted (signature check
// stays, expiry check dropped — Auth header is the real credential).
func TestGreaderEditExpiredTokenAccepted(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	item := db.ListItems(model.ItemFilter{}, 1, true, false)[0]

	expired := greaderToken(server.greaderSecret(nil), "t", time.Now().Add(-48*time.Hour))
	form := url.Values{
		"i": {fmt.Sprintf("%d", item.Id)},
		"a": {"com.google/read"},
		"T": {expired},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"ok":true`) {
		t.Fatalf("expired-but-signed T should be accepted, got %d %q", recorder.Code, recorder.Body.String())
	}
	if got := db.GetItem(item.Id).Status; got != model.READ {
		t.Errorf("expired-but-signed T should mark read, got %v", got)
	}
}

func TestGreaderMarkAllRead(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	token := greaderActionToken(t, server, auth)
	feeds := db.ListFeeds()

	// mark one feed's items read via s=feed/<id>
	form := url.Values{
		"s": {fmt.Sprintf("feed/%d", feeds[0].Id)},
		"T": {token},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/mark-all-as-read", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	for _, item := range db.ListItems(model.ItemFilter{}, 10, false, false) {
		if item.FeedId == feeds[0].Id {
			continue
		}
		if item.Status != model.UNREAD {
			t.Errorf("item %d outside feed %d should stay unread", item.Id, feeds[0].Id)
		}
	}
}

func TestGreaderMarkAllReadByFolderAndTS(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	token := greaderActionToken(t, server, auth)

	// folder scope + ts cutoff: only items dated before ts get read
	form := url.Values{
		"s":  {"user/-/label/news"},
		"ts": {fmt.Sprintf("%d", time.Now().Add(2*time.Hour).Unix())},
		"T":  {token},
	}
	recorder := greaderPost(t, server, auth, "/greader/reader/api/0/mark-all-as-read", form)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	unread := model.UNREAD
	remaining := db.ListItems(model.ItemFilter{Status: &unread}, 10, false, false)
	if len(remaining) == 0 {
		t.Error("ts cutoff should leave newer items unread")
	}
}

func TestGreaderUserInfo(t *testing.T) {
	server, _ := greaderTestServer(t)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/user-info", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), `"userId"`) {
		t.Errorf("unexpected body %s", recorder.Body.String())
	}
	if recorder = greaderGet(t, server, "/greader/reader/api/0/user-info", ""); recorder.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated user-info got status %d", recorder.Code)
	}
}

func TestGreaderStreamContentsFluentReaderFields(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	items := db.ListItems(model.ItemFilter{}, 10, true, true)
	db.UpdateItem(items[0].Id, model.UpdateItemParams{Status: newStarred()})
	auth := greaderLogin(t, server)

	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/contents?output=json&n=4", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	var resp struct {
		Items []struct {
			ID            string `json:"id"`
			Canonical     []struct {
				Href string `json:"href"`
			} `json:"canonical"`
			CrawlTimeMsec string `json:"crawlTimeMsec"`
			Origin        struct {
				StreamID string `json:"streamId"`
			} `json:"origin"`
			Summary    struct{ Content string `json:"content"` } `json:"summary"`
			Categories []string `json:"categories"`
			Published  int64    `json:"published"`
		} `json:"items"`
		Continuation string `json:"continuation"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if len(resp.Items) != 4 {
		t.Fatalf("expected 4 items, got %d", len(resp.Items))
	}
	feedIDs := make(map[string]bool)
	for _, feed := range db.ListFeeds() {
		feedIDs[fmt.Sprintf("feed/%d", feed.Id)] = true
	}
	starredSeen := false
	for _, item := range resp.Items {
		if !strings.HasPrefix(item.ID, "tag:google.com,2005:reader/item/") {
			t.Errorf("bad item id %q", item.ID)
		}
		if len(item.Canonical) == 0 || item.Canonical[0].Href == "" {
			t.Errorf("missing canonical href for %q", item.ID)
		}
		if _, err := strconv.ParseInt(item.CrawlTimeMsec, 10, 64); err != nil {
			t.Errorf("bad crawlTimeMsec %q: %v", item.CrawlTimeMsec, err)
		}
		if item.Summary.Content == "" {
			t.Errorf("empty summary content for %q", item.ID)
		}
		if !feedIDs[item.Origin.StreamID] {
			t.Errorf("origin.streamId %q not found in subscriptions", item.Origin.StreamID)
		}
		if item.Published <= 0 {
			t.Errorf("missing published for %q", item.ID)
		}
		has := func(want string) bool {
			for _, c := range item.Categories {
				if c == want {
					return true
				}
			}
			return false
		}
		if !has("user/-/state/com.google/reading-list") || !has(item.Origin.StreamID) {
			t.Errorf("categories missing stream tags: %v", item.Categories)
		}
		if has("user/-/state/com.google/starred") {
			starredSeen = true
		}
	}
	if !starredSeen {
		t.Error("starred item should carry the starred category")
	}
	if resp.Continuation == "" {
		t.Error("expected continuation with more items available")
	}
}

func TestGreaderStreamContentsPaginationAndFilter(t *testing.T) {
	server, _ := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)

	seen := make(map[string]bool)
	cursor := ""
	for page := 0; page < 10; page++ {
		path := "/greader/reader/api/0/stream/contents?n=2&xt=user/-/state/com.google/read"
		if cursor != "" {
			path += "&c=" + url.QueryEscape(cursor)
		}
		recorder := greaderGet(t, server, path, auth)
		if recorder.Code != http.StatusOK {
			t.Fatalf("got status %d", recorder.Code)
		}
		var resp struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			Continuation string `json:"continuation"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
			t.Fatalf("bad json: %v", err)
		}
		for _, item := range resp.Items {
			if seen[item.ID] {
				t.Errorf("item repeated across pages: %s", item.ID)
			}
			seen[item.ID] = true
		}
		if resp.Continuation == "" {
			break
		}
		cursor = resp.Continuation
	}
	if len(seen) != 6 {
		t.Errorf("expected 6 unread items across pages, got %d", len(seen))
	}

	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/contents?s=feed/abc", auth)
	if recorder.Code != http.StatusBadRequest {
		t.Errorf("bad stream got status %d", recorder.Code)
	}
}

func TestGreaderParseItemIDLongForm(t *testing.T) {
	cases := map[string]int64{
		"156283":                                      156283,
		"tag:google.com,2005:reader/item/156283":      156283,
		"tag:google.com,2005:reader/item/0000000000000001": 1,
	}
	for raw, want := range cases {
		got, ok := greaderParseItemID(raw)
		if !ok || got != want {
			t.Errorf("greaderParseItemID(%q) = %d, %v; want %d", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "abc", "tag:google.com,2005:reader/item/zz"} {
		if _, ok := greaderParseItemID(raw); ok {
			t.Errorf("greaderParseItemID(%q) unexpectedly succeeded", raw)
		}
	}
}

// Fluent Reader echoes the first item's crawlTimeMsec back as `ot` on the next
// sync, and breaks its loop when it sees that item (lastId). `ot` must therefore
// be exclusive, otherwise the whole page is discarded and the list is empty.
func TestGreaderStreamContentsOTExclusive(t *testing.T) {
	server, _ := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)

	first := greaderGet(t, server, "/greader/reader/api/0/stream/contents?n=2", auth)
	var page struct {
		Items []struct {
			ID            string `json:"id"`
			CrawlTimeMsec string `json:"crawlTimeMsec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(page.Items))
	}
	lastID := page.Items[0].ID
	ot := page.Items[0].CrawlTimeMsec
	ms, err := strconv.ParseInt(ot, 10, 64)
	if err != nil {
		t.Fatalf("bad crawlTimeMsec %q: %v", ot, err)
	}

	// a new article arrives after the previous sync
	db := server.Storage.(*localStorage).storage
	feed := db.ListFeeds()[0]
	db.CreateItems([]model.Item{{
		GUID: "arrived-later", FeedId: feed.Id, Title: "new",
		Date: time.UnixMilli(ms).Add(2 * time.Hour), Status: model.UNREAD,
	}})

	next := greaderGet(t, server, fmt.Sprintf("/greader/reader/api/0/stream/contents?n=100&ot=%d", ms/1000), auth)
	var second struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(next.Body.Bytes(), &second); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	for _, item := range second.Items {
		if item.ID == lastID {
			t.Errorf("ot=%s must exclude lastId %s, but it was returned", ot, lastID)
		}
	}
	if len(second.Items) == 0 {
		t.Error("expected the remaining items after the first page")
	}
}

func TestGreaderParseLimit(t *testing.T) {
	for raw, want := range map[string]int{"": 20, "0": 20, "nope": 20, "37": 37, "5000": 1000} {
		if got := greaderParseLimit(raw); got != want {
			t.Errorf("greaderParseLimit(%q) = %d, want %d", raw, got, want)
		}
	}
}

// Mirrors the request sequence in Fluent Reader's greader.ts: authenticate →
// updateSources → syncItems → fetchItems → markRead. The client never sends T
// and uses full "user/-/state/com.google/*" tags on writeback.
func TestGreaderFluentReaderFlow(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)

	if rec := greaderGet(t, server, "/greader/reader/api/0/user-info", auth); rec.Code != http.StatusOK {
		t.Fatalf("user-info got %d", rec.Code)
	}

	rec := greaderGet(t, server, "/greader/reader/api/0/subscription/list?output=json", auth)
	var subs struct {
		Subscriptions []struct {
			ID string `json:"id"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &subs); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	streamIDs := make(map[string]bool)
	for _, sub := range subs.Subscriptions {
		streamIDs[sub.ID] = true
	}
	if len(streamIDs) == 0 {
		t.Fatal("no subscriptions returned")
	}

	rec = greaderGet(t, server, "/greader/reader/api/0/stream/items/ids?output=json&s=user%2F-%2Fstate%2Fcom.google%2Freading-list&xt=user%2F-%2Fstate%2Fcom.google%2Fread&n=1000", auth)
	var refs struct {
		ItemRefs []struct {
			ID string `json:"id"`
		} `json:"itemRefs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refs); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if len(refs.ItemRefs) != 6 {
		t.Fatalf("expected 6 unread item refs, got %d", len(refs.ItemRefs))
	}

	rec = greaderGet(t, server, "/greader/reader/api/0/stream/contents?output=json&n=1000", auth)
	var content struct {
		Items []struct {
			ID            string `json:"id"`
			Origin        struct {
				StreamID string `json:"streamId"`
			} `json:"origin"`
			Canonical     []struct{ Href string `json:"href"` } `json:"canonical"`
			CrawlTimeMsec string `json:"crawlTimeMsec"`
			Summary       struct{ Content string `json:"content"` } `json:"summary"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &content); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if len(content.Items) != 6 {
		t.Fatalf("expected 6 items, got %d", len(content.Items))
	}
	for _, item := range content.Items {
		if !streamIDs[item.Origin.StreamID] {
			t.Errorf("origin %q not found in subscriptions", item.Origin.StreamID)
		}
		if len(item.Canonical) == 0 || item.Canonical[0].Href == "" {
			t.Errorf("missing canonical href for %s", item.ID)
		}
		if _, err := strconv.ParseInt(item.CrawlTimeMsec, 10, 64); err != nil {
			t.Errorf("bad crawlTimeMsec %q: %v", item.CrawlTimeMsec, err)
		}
		if item.Summary.Content == "" {
			t.Errorf("empty summary content for %q", item.ID)
		}
	}

	const prefix = "tag:google.com,2005:reader/item/"
	serviceRef := strings.TrimPrefix(content.Items[0].ID, prefix)
	id, ok := greaderParseItemID(serviceRef)
	if !ok {
		t.Fatalf("bad serviceRef %q", serviceRef)
	}
	form := url.Values{
		"i": {serviceRef},
		"a": {"user/-/state/com.google/read"},
	}
	rec = greaderPost(t, server, auth, "/greader/reader/api/0/edit-tag", form)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("markRead got %d %q", rec.Code, rec.Body.String())
	}
	if got := db.GetItem(id).Status; got != model.READ {
		t.Errorf("markRead status = %v, want read", got)
	}
}

// greaderSubIngestor is a scriptable FeedIngestor: the first AddFeed call
// returns Choices (if set), later calls return the feed — enough to replay
// the discovery-negotiation path deterministically.
type greaderSubIngestor struct {
	feed    *model.Feed
	choices []FeedLink
	calls   int
}

func (f *greaderSubIngestor) AddFeed(ctx context.Context, store storage.Storage, link FeedLink) (AddFeedResult, error) {
	f.calls++
	if f.calls == 1 && len(f.choices) > 0 {
		return AddFeedResult{Choices: f.choices}, nil
	}
	feed := store.CreateFeed(model.CreateFeedParams{
		Title:    f.feed.Title,
		Link:     f.feed.Link,
		FeedLink: f.feed.FeedLink,
	})
	if feed == nil {
		return AddFeedResult{}, fmt.Errorf("create feed failed")
	}
	return AddFeedResult{Feed: feed}, nil
}

func (f *greaderSubIngestor) AddOPML(ctx context.Context, store storage.Storage, file io.Reader) error {
	return nil
}

func greaderSubServer(t *testing.T, ingestor FeedIngestor) (*Server, storage.Storage) {
	t.Helper()
	server, db := greaderTestServer(t)
	server.Ingestor = ingestor
	return server, db
}

func TestGreaderSubscriptionEditSubscribeAndLabel(t *testing.T) {
	feed := &model.Feed{Id: 1, Title: "Example", FeedLink: "http://example.com/feed.xml"}
	ingestor := &greaderSubIngestor{feed: feed}
	server, db := greaderSubServer(t, ingestor)
	auth := greaderLogin(t, server)

	form := url.Values{
		"ac": {"subscribe"},
		"s":  {"http://example.com/feed.xml"},
		"a":  {"user/-/label/News"},
	}
	rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit", form)
	if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
		t.Fatalf("subscribe got %d %q", rec.Code, rec.Body.String())
	}
	if ingestor.calls != 1 {
		t.Fatalf("AddFeed calls = %d, want 1", ingestor.calls)
	}
	folders := db.ListFolders()
	if len(folders) != 1 || folders[0].Title != "News" {
		t.Fatalf("folders = %+v, want one label News", folders)
	}
	feeds := db.ListFeeds()
	if len(feeds) != 1 {
		t.Fatalf("feeds = %+v, want one", feeds)
	}
	if feeds[0].FeedLink != "http://example.com/feed.xml" {
		t.Errorf("feed_link = %q", feeds[0].FeedLink)
	}
	if feeds[0].FolderId == nil || *feeds[0].FolderId != folders[0].Id {
		t.Errorf("feed folder = %v, want label News (id %d)", feeds[0].FolderId, folders[0].Id)
	}
}

func TestGreaderSubscriptionEditIdempotentSubscribe(t *testing.T) {
	feed := &model.Feed{Id: 1, Title: "Example", FeedLink: "http://example.com/feed.xml"}
	server, _ := greaderSubServer(t, &greaderSubIngestor{feed: feed})
	auth := greaderLogin(t, server)
	form := url.Values{"ac": {"subscribe"}, "s": {"feed/http://example.com/feed.xml"}}
	for i := 0; i < 2; i++ {
		rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit", form)
		if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
			t.Fatalf("subscribe #%d got %d %q", i+1, rec.Code, rec.Body.String())
		}
	}
}

func TestGreaderSubscriptionEditUnsubscribe(t *testing.T) {
	server, db := greaderSubServer(t, &greaderSubIngestor{})
	auth := greaderLogin(t, server)
	feed := db.CreateFeed(model.CreateFeedParams{Title: "x", FeedLink: "http://example.com/feed.xml"})

	rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit",
		url.Values{"ac": {"unsubscribe"}, "s": {fmt.Sprintf("feed/%d", feed.Id)}})
	if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
		t.Fatalf("unsubscribe got %d %q", rec.Code, rec.Body.String())
	}
	if db.GetFeed(feed.Id) != nil {
		t.Fatal("feed still present after unsubscribe")
	}
	// unknown id: lenient OK; malformed stream: 400
	rec = greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit",
		url.Values{"ac": {"unsubscribe"}, "s": {"feed/99999"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("unknown id got %d, want 200", rec.Code)
	}
	rec = greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit",
		url.Values{"ac": {"unsubscribe"}, "s": {"feed/notanumber"}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed id got %d, want 400", rec.Code)
	}
}

func TestGreaderSubscriptionEditTitleAndLabels(t *testing.T) {
	server, db := greaderSubServer(t, &greaderSubIngestor{})
	auth := greaderLogin(t, server)
	folder := db.CreateFolder("Old")
	feed := db.CreateFeed(model.CreateFeedParams{Title: "x", FeedLink: "http://example.com/feed.xml", FolderID: &folder.Id})

	// r removes the old label, a adds the new one; r runs before a
	form := url.Values{
		"ac": {"edit"},
		"s":  {fmt.Sprintf("feed/%d", feed.Id)},
		"r":  {"user/-/label/Old"},
		"a":  {"user/-/label/New"},
		"t":  {"Renamed"},
	}
	rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/edit", form)
	if rec.Code != http.StatusOK || rec.Body.String() != "OK" {
		t.Fatalf("edit got %d %q", rec.Code, rec.Body.String())
	}
	updated := db.GetFeed(feed.Id)
	if updated.Title != "Renamed" {
		t.Errorf("title = %q, want Renamed", updated.Title)
	}
	var newID int64
	for _, f := range db.ListFolders() {
		if f.Title == "New" {
			newID = f.Id
		}
	}
	if updated.FolderId == nil || *updated.FolderId != newID {
		t.Errorf("folder = %v, want label New (id %d)", updated.FolderId, newID)
	}
}

func TestGreaderSubscriptionEditAuth(t *testing.T) {
	server, _ := greaderSubServer(t, &greaderSubIngestor{})
	form := url.Values{"ac": {"unsubscribe"}, "s": {"feed/1"}}
	rec := greaderPost(t, server, "", "/greader/reader/api/0/subscription/edit", form)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no-auth got %d, want 401", rec.Code)
	}
}

func TestGreaderQuickAdd(t *testing.T) {
	feed := &model.Feed{Id: 7, Title: "Example", FeedLink: "http://example.com/feed.xml"}
	server, _ := greaderSubServer(t, &greaderSubIngestor{feed: feed})
	auth := greaderLogin(t, server)

	rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/quickadd",
		url.Values{"quickadd": {"http://example.com"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("quickadd got %d %q", rec.Code, rec.Body.String())
	}
	var body struct {
		StreamID   string `json:"streamId"`
		StreamName string `json:"streamName"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if body.StreamID != "feed/1" || body.StreamName != "Example" {
		t.Errorf("body = %+v", body)
	}

	// missing url → 400
	rec = greaderPost(t, server, auth, "/greader/reader/api/0/subscription/quickadd", url.Values{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing url got %d, want 400", rec.Code)
	}

	// no ingestor → 500
	server2, _ := greaderTestServer(t)
	auth2 := greaderLogin(t, server2)
	rec = greaderPost(t, server2, auth2, "/greader/reader/api/0/subscription/quickadd",
		url.Values{"quickadd": {"http://example.com"}})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("no ingestor got %d, want 500", rec.Code)
	}
}

func TestGreaderQuickAddChoicesTakesFirst(t *testing.T) {
	feed := &model.Feed{Id: 3, Title: "Chosen", FeedLink: "http://example.com/rss"}
	ingestor := &greaderSubIngestor{
		feed:    feed,
		choices: []FeedLink{{URL: "http://example.com/rss", Title: "Chosen"}, {URL: "http://example.com/atom", Title: "Other"}},
	}
	server, _ := greaderSubServer(t, ingestor)
	auth := greaderLogin(t, server)

	rec := greaderPost(t, server, auth, "/greader/reader/api/0/subscription/quickadd",
		url.Values{"quickadd": {"http://example.com"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("quickadd got %d %q", rec.Code, rec.Body.String())
	}
	var body struct {
		StreamID string `json:"streamId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad json: %v", err)
	}
	if body.StreamID != "feed/1" {
		t.Errorf("streamId = %q, want feed/1", body.StreamID)
	}
	if ingestor.calls != 2 {
		t.Errorf("AddFeed calls = %d, want 2 (discover + subscribe choice)", ingestor.calls)
	}
}

// Regression: a client whose endpoint has a trailing "/" produces
// /greader//reader/... requests; the mux's path-cleaning redirect drops the
// Authorization header, so the doubled path must be served directly.
func TestGreaderToleratesDoubleSlashPath(t *testing.T) {
	server, db := greaderTestServer(t)
	feed := db.CreateFeed(model.CreateFeedParams{Title: "x", FeedLink: "http://example.com/feed.xml"})
	db.CreateItems([]model.Item{{GUID: "g1", FeedId: feed.Id, Title: "t", Link: "http://e.com/1", Date: time.Now(), Status: model.UNREAD, Content: "c"}})

	auth := greaderLogin(t, server)
	request := httptest.NewRequest("GET", "/greader//reader/api/0/subscription/list?output=json", nil)
	request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("doubled-slash request got %d, want 200", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), `"id":"feed/`+strconv.FormatInt(feed.Id, 10)+`"`) {
		t.Errorf("body = %q, want the subscription", recorder.Body.String())
	}
}

// Regression: Fluent Reader Lite compares itemRefs ids against its locally
// stored (decimal, compacted) item ids without reformatting them — hex ids
// here made it mark every item read on sync.
func TestGreaderStreamItemsIDsDecimalForSync(t *testing.T) {
	server, db := greaderTestServer(t)
	greaderCursorTestSeed(t, server)
	auth := greaderLogin(t, server)
	recorder := greaderGet(t, server, "/greader/reader/api/0/stream/items/ids?output=json&s=user%2F-%2Fstate%2Fcom.google%2Freading-list&xt=user%2F-%2Fstate%2Fcom.google%2Fread&n=1000", auth)
	if recorder.Code != http.StatusOK {
		t.Fatalf("got status %d", recorder.Code)
	}
	for _, ref := range strings.Split(recorder.Body.String(), `"id":"`) {
		if ref == "" {
			continue
		}
		id := strings.SplitN(ref, `"`, 2)[0]
		if strings.HasPrefix(id, "0") && len(id) == 16 {
			t.Errorf("itemRefs id %q is long-form hex; want decimal for FRL sync", id)
		}
	}
	_ = db
}

func greaderRenameTag(t *testing.T, server *Server, auth, oldLabel, newLabel string) *httptest.ResponseRecorder {
	form := url.Values{"s": {oldLabel}, "dest": {newLabel}}
	request := httptest.NewRequest("POST", "/greader/reader/api/0/rename-tag", strings.NewReader(form.Encode()))
	request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestGreaderRenameTag(t *testing.T) {
	server, db := greaderTestServer(t)
	folder := db.CreateFolder("old")
	auth := greaderLogin(t, server)

	recorder := greaderRenameTag(t, server, auth, "user/-/label/old", "user/-/label/new")
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "OK") {
		t.Fatalf("rename-tag got %d %q", recorder.Code, recorder.Body.String())
	}
	titles := []string{}
	for _, f := range db.ListFolders() {
		titles = append(titles, f.Title)
	}
	if len(titles) != 1 || titles[0] != "new" {
		t.Errorf("folders = %q, want [new]", titles)
	}
	_ = folder
}

func TestGreaderDisableTag(t *testing.T) {
	server, db := greaderTestServer(t)
	folder := db.CreateFolder("gone")
	feed := db.CreateFeed(model.CreateFeedParams{Title: "x", FeedLink: "http://e.com/f.xml", FolderID: &folder.Id})
	auth := greaderLogin(t, server)

	form := url.Values{"s": {"user/-/label/gone"}}
	request := httptest.NewRequest("POST", "/greader/reader/api/0/disable-tag", strings.NewReader(form.Encode()))
	request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "OK") {
		t.Fatalf("disable-tag got %d %q", recorder.Code, recorder.Body.String())
	}
	if len(db.ListFolders()) != 0 {
		t.Error("folder not deleted")
	}
	if kept := db.GetFeed(feed.Id); kept == nil || kept.FolderId != nil {
		t.Error("feed should survive with no folder after disable-tag")
	}
	// unknown label: lenient OK
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest("POST", "/greader/reader/api/0/disable-tag", strings.NewReader("s=user/-/label/unknown"))
	request.Header.Set("Authorization", "GoogleLogin auth="+auth)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Errorf("unknown label got %d, want 200", recorder.Code)
	}
}

func TestGreaderStreamFilterExtendedStreams(t *testing.T) {
	folders := []model.Folder{{Id: 7, Title: "news"}}
	cases := map[string]func(t *testing.T, f model.ItemFilter, err error){
		"user/-/state/com.google/kept-unread": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.Status == nil || *f.Status != model.UNREAD {
				t.Errorf("kept-unread filter = %+v err %v", f, err)
			}
		},
		"user/42/state/com.google/kept-unread": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.Status == nil || *f.Status != model.UNREAD {
				t.Errorf("kept-unread (uid prefix) filter = %+v err %v", f, err)
			}
		},
		"user/42/label/news": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.FolderID == nil || *f.FolderID != 7 {
				t.Errorf("label (uid prefix) filter = %+v err %v", f, err)
			}
		},
		"user/-/state/com.google/broadcast": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.FeedID == nil || *f.FeedID != -1 {
				t.Errorf("broadcast filter = %+v err %v", f, err)
			}
		},
		"user/-/state/com.google/like": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.FeedID == nil || *f.FeedID != -1 {
				t.Errorf("like filter = %+v err %v", f, err)
			}
		},
		"user/-/state/com.google/broadcast-friends": func(t *testing.T, f model.ItemFilter, err error) {
			if err != nil || f.FeedID == nil || *f.FeedID != -1 {
				t.Errorf("broadcast-friends filter = %+v err %v", f, err)
			}
		},
		"user/-/state/com.google/bogus": func(t *testing.T, f model.ItemFilter, err error) {
			if err == nil {
				t.Error("bogus stream accepted; want error")
			}
		},
	}
	for stream, check := range cases {
		f, err := greaderStreamFilter(stream, folders)
		check(t, f, err)
	}
}

// The MCP facade must be disabled without YARR_MCP_TOKEN (404) and serve
// tools with a Bearer token over Streamable HTTP.
type bearerRoundTripper struct{ token string }

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestMCPFacadeAuthAndTools(t *testing.T) {
	server, db := greaderTestServer(t)
	feed := db.CreateFeed(model.CreateFeedParams{Title: "feedA", FeedLink: "http://e.com/a.xml"})
	db.CreateItems([]model.Item{{GUID: "g1", FeedId: feed.Id, Title: "unread item", Link: "http://e.com/1", Date: time.Now(), Status: model.UNREAD, Content: "<p>hello</p>"}})

	ts := httptest.NewServer(server.mcpGuard(server.mcpHandler()))
	defer ts.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	ctx := context.Background()
	derivedKey := server.Auth.FeverAPIKey(nil)
	httpClient := &http.Client{Transport: bearerRoundTripper{token: derivedKey}}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: httpClient}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_unread_count", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("get_unread_count failed: %v", res.Content)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "feedA") {
		t.Errorf("unread counts = %q, want feedA", text)
	}

	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "list_subscriptions", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "feedA") {
		t.Errorf("list_subscriptions missing feed")
	}

	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_items",
		Arguments: map[string]any{"unread_only": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "unread item") {
		t.Errorf("get_items missing seeded item: %q", res.Content[0].(*mcp.TextContent).Text)
	}
}

func TestMCPFacadeDisabledWithoutCredentials(t *testing.T) {
	server, _ := greaderTestServer(t)
	server.Auth = nil // no credentials: facade must stay disabled
	ts := httptest.NewServer(server.mcpGuard(server.mcpHandler()))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("disabled facade got %d, want 404", resp.StatusCode)
	}
}

func TestMCPFacadeRejectsWrongToken(t *testing.T) {
	server, _ := greaderTestServer(t)
	ts := httptest.NewServer(server.mcpGuard(server.mcpHandler()))
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("wrong token got %d, want 401", resp.StatusCode)
	}
}

func TestMCPGetItemsFiltersAndBatchMarkRead(t *testing.T) {
	server, db := greaderTestServer(t)
	feed := db.CreateFeed(model.CreateFeedParams{Title: "feedA", FeedLink: "http://e.com/a.xml"})
	db.CreateItems([]model.Item{
		{GUID: "g1", FeedId: feed.Id, Title: "old long", Link: "http://e.com/1", Date: time.Now().AddDate(0, 0, -5), Status: model.UNREAD, Content: strings.Repeat("<p>old content</p>", 200)},
		{GUID: "g2", FeedId: feed.Id, Title: "recent unread", Link: "http://e.com/2", Date: time.Now(), Status: model.UNREAD, Content: "<p>recent content</p>"},
	})

	ts := httptest.NewServer(server.mcpGuard(server.mcpHandler()))
	defer ts.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	ctx := context.Background()
	httpClient := &http.Client{Transport: bearerRoundTripper{token: server.Auth.FeverAPIKey(nil)}}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: httpClient}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	// since filter: the 5-day-old item is outside the window
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_items",
		Arguments: map[string]any{"unread_only": true, "since": time.Now().AddDate(0, 0, -1).Format("2006-01-02")},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, "old long") {
		t.Errorf("since filter should exclude the 5-day-old item: %q", text)
	}
	if !strings.Contains(text, "recent unread") {
		t.Errorf("since filter should include today's item: %q", text)
	}

	// full_content: the 200-repetition content must survive untruncated
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_items",
		Arguments: map[string]any{"full_content": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if text = res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "old content") {
		t.Errorf("full_content missing old item: %q", text)
	}

	// batch mark read
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "mark_items_read",
		Arguments: map[string]any{"item_ids": []int64{1, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "marked 2 of 2") {
		t.Errorf("batch result: %q", res.Content[0].(*mcp.TextContent).Text)
	}
	for _, id := range []int64{1, 2} {
		if got := db.GetItem(id).Status; got != model.READ {
			t.Errorf("item %d status = %v, want READ", id, got)
		}
	}

	// invalid since → tool error
	res, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_items",
		Arguments: map[string]any{"since": "not-a-date"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Error("invalid since should yield a tool error")
	}
}
