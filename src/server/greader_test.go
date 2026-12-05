package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if !strings.Contains(recorder.Body.String(), fmt.Sprintf(`"id":"%016x"`, items[0].Id)) {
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
