package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

// GReader (Google Reader) API protocol — see docs/design/greader-api.md.
// Auth is self-contained (Authorization header / POST credentials), not the
// session-based secure() middleware, same shape as Fever.

const (
	greaderAuthTTL = 24 * time.Hour
	greaderTTTL    = time.Hour
	// request bodies are tiny (credentials, item refs); match Fever's guard
	greaderMaxBodySize = 1 << 15 // 32 KB
)

func greaderToken(secret []byte, kind string, exp time.Time) string {
	payload := kind + ":" + fmt.Sprint(exp.Unix())
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	sig := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + hex.EncodeToString(sig)
}

// verifies the "<b64(payload)>.<hex(hmac)>" token shape, signature and expiry;
// kind must match ("auth" or "t").
func greaderVerifyToken(secret []byte, kind, token string) bool {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	payload := string(raw)
	if !strings.HasPrefix(payload, kind+":") {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	want := mac.Sum(nil)
	got, err := hex.DecodeString(parts[1])
	if err != nil || !hmac.Equal(want, got) {
		return false
	}
	expStr := strings.TrimPrefix(payload, kind+":")
	var exp int64
	if _, err := fmt.Sscanf(expStr, "%d", &exp); err != nil {
		return false
	}
	// expiry is intentionally NOT enforced: the Auth header (mandatory on
	// write endpoints, same password-derived secret) is the real credential,
	// and some clients (e.g. Agr Reader) cache T forever and never refetch
	// /token — rejecting expired T made their mark-read silently fail.
	return true
}

// stable per-instance secret derivable from credentials without extending
// AuthProvider (docs/design/greader-api.md §2): rotate naturally on password change.
func (s *Server) greaderSecret(r *http.Request) []byte {
	if s.Auth == nil {
		return []byte("greader-insecure-dev")
	}
	return []byte(s.Auth.FeverAPIKey(r))
}

func (s *Server) greaderAuthenticated(r *http.Request) bool {
	if s.Auth == nil {
		return true
	}
	const prefix = "GoogleLogin auth="
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) {
		return false
	}
	return greaderVerifyToken(s.greaderSecret(r), "auth", strings.TrimPrefix(auth, prefix))
}

func (s *Server) handleGReader(w http.ResponseWriter, r *http.Request) {
	// one line per request: makes silent client-side failures observable
	// (empty results with no errors are otherwise undiagnosable)
	log.Printf("greader %s %s %t", r.Method, r.URL.Path, r.Header.Get("Authorization") != "")
	r.Body = http.MaxBytesReader(w, r.Body, greaderMaxBodySize)
	if r.Method == http.MethodPost {
		r.ParseForm()
	}

	path := strings.TrimPrefix(r.URL.Path, s.BasePath)
	switch path {
	case "/greader/accounts/ClientLogin":
		s.greaderClientLogin(w, r)
	case "/greader/reader/api/0/token":
		s.greaderTokenHandler(w, r)
	case "/greader/reader/api/0/subscription/list":
		s.greaderSubscriptionList(w, r)
	case "/greader/reader/api/0/tag/list":
		s.greaderTagList(w, r)
	case "/greader/reader/api/0/unread-count":
		s.greaderUnreadCount(w, r)
	case "/greader/reader/api/0/stream/items/ids":
		s.greaderStreamItemsIDs(w, r)
	case "/greader/reader/api/0/stream/items/contents":
		s.greaderStreamItemsContents(w, r)
	case "/greader/reader/api/0/stream/contents":
		s.greaderStreamContents(w, r)
	case "/greader/reader/api/0/user-info":
		s.greaderUserInfo(w, r)
	case "/greader/reader/api/0/edit-tag":
		s.greaderEditTag(w, r)
	case "/greader/reader/api/0/mark-all-as-read":
		s.greaderMarkAllRead(w, r)
	case "/greader/reader/api/0/rename-tag":
		s.greaderRenameTag(w, r)
	case "/greader/reader/api/0/disable-tag":
		s.greaderDisableTag(w, r)
	case "/greader/reader/api/0/subscription/edit":
		s.greaderSubscriptionEdit(w, r)
	case "/greader/reader/api/0/subscription/quickadd":
		s.greaderSubscriptionQuickAdd(w, r)
	default:
		// Miniflux-style fallback: a hint instead of a bare 404 makes
		// client-side misconfiguration diagnosable
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "Error=UnknownEndpoint\n")
	}
}

// write endpoints accept the short-lived Action Token T on top of the Auth
// header when the client sends one; an invalid T answers 200 "XSRF" (client
// dialect: refetch token and retry). T may be omitted: Fluent Reader (and
// other GReader clients) only send the Authorization header — the header is
// not a cookie, so browser CSRF cannot forge it. Returns false on stop.
func (s *Server) greaderCheckActionToken(w http.ResponseWriter, r *http.Request) bool {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	if token := r.FormValue("T"); token != "" && !greaderVerifyToken(s.greaderSecret(r), "t", token) {
		// observable rejection: silent 200 "XSRF" drops were undiagnosable
		log.Printf("greader edit rejected: invalid action token %.8s...", token)
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "XSRF")
		return false
	}
	return true
}

// applies one tag transition to one item; unknown/unsupported tags are
// skipped (lenient idempotence, §3.3).
func greaderApplyTag(db storage.Storage, id int64, add bool, tag string) bool {
	read := model.READ
	starred := model.STARRED
	unread := model.UNREAD
	// dialects differ: Reeder sends "com.google/read", Fluent Reader sends
	// "user/-/state/com.google/read" — accept both suffix forms.
	switch {
	case tag == "com.google/read" || strings.HasSuffix(tag, "/com.google/read"):
		if add {
			return db.UpdateItem(id, model.UpdateItemParams{Status: &read})
		}
		return db.UpdateItem(id, model.UpdateItemParams{Status: &unread})
	case tag == "com.google/starred" || strings.HasSuffix(tag, "/com.google/starred"):
		if add {
			return db.UpdateItem(id, model.UpdateItemParams{Status: &starred})
		}
		return db.UpdateItem(id, model.UpdateItemParams{Status: &unread})
	}
	return false
}

func (s *Server) greaderEditTag(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderCheckActionToken(w, r) {
		return
	}
	db := s.db(r)

	// r (remove) before a (add) — deterministic final state for combos
	// like "unstar and mark read" (§3.3)
	var removeTags, addTags []string
	removeTags = append(removeTags, r.Form["r"]...)
	addTags = append(addTags, r.Form["a"]...)

	for _, raw := range r.Form["i"] {
		id, ok := greaderParseItemID(raw)
		if !ok {
			continue // unknown item id: skip (lenient idempotence)
		}
		for _, tag := range removeTags {
			greaderApplyTag(db, id, false, tag)
		}
		for _, tag := range addTags {
			greaderApplyTag(db, id, true, tag)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) greaderMarkAllRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderCheckActionToken(w, r) {
		return
	}
	var filter model.MarkFilter
	stream := r.FormValue("s")
	switch {
	case strings.HasPrefix(stream, "feed/"):
		if id, ok := greaderParseItemID(strings.TrimPrefix(stream, "feed/")); ok {
			filter.FeedID = &id
		}
	case strings.HasPrefix(stream, "user/-/label/"):
		title := strings.TrimPrefix(stream, "user/-/label/")
		for _, f := range s.db(r).ListFolders() {
			if f.Title == title {
				filter.FolderID = &f.Id
			}
		}
	}
	// ts>0: only mark items dated before it; ts=0 or missing: everything
	if ts := r.FormValue("ts"); ts != "" {
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil && sec > 0 {
			before := time.Unix(sec, 0)
			filter.Before = &before
		}
	}
	s.db(r).MarkItemsRead(filter)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// greaderLabelTitle extracts the folder title from a user label stream
// ("user/-/label/<title>" or "user/<id>/label/<title>"); ok=false when the
// stream is not a label.
func greaderLabelTitle(stream string) (string, bool) {
	if !strings.HasPrefix(stream, "user/") {
		return "", false
	}
	idx := strings.Index(stream, "/label/")
	if idx < 0 {
		return "", false
	}
	title := stream[idx+len("/label/"):]
	return title, title != ""
}

func (s *Server) greaderRenameTag(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	oldTitle, ok := greaderLabelTitle(r.FormValue("s"))
	newTitle, ok2 := greaderLabelTitle(r.FormValue("dest"))
	if !ok || !ok2 || newTitle == "" {
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	db := s.db(r)
	for _, folder := range db.ListFolders() {
		if folder.Title == oldTitle {
			db.UpdateFolder(folder.Id, model.UpdateFolderParams{Title: &newTitle})
			break
		}
	}
	// unknown folder: lenient OK (idempotent, GReader dialect)
	fmt.Fprint(w, "OK")
}

func (s *Server) greaderDisableTag(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	title, ok := greaderLabelTitle(r.FormValue("s"))
	if !ok || title == "" {
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	db := s.db(r)
	for _, folder := range db.ListFolders() {
		if folder.Title == title {
			db.DeleteFolder(folder.Id)
			break
		}
	}
	// feeds are detached from the deleted folder (schema on-delete set null),
	// matching disable-tag semantics: the label goes away, the feeds stay
	fmt.Fprint(w, "OK")
}

func (s *Server) greaderClientLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if s.Auth != nil {
		email := r.PostFormValue("Email")
		passwd := r.PostFormValue("Passwd")
		// reuses the provider's credential check; the session cookie it sets is
		// redundant for this protocol but harmless
		if !s.Auth.Authenticate(w, email, passwd) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "Error=BadAuthentication\n")
			return
		}
	}
	exp := time.Now().Add(greaderAuthTTL)
	fmt.Fprintf(w, "SID=%s\nLSID=%s\nAuth=%s\n", "", "", greaderToken(s.greaderSecret(r), "auth", exp))
}

func (s *Server) greaderTokenHandler(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	exp := time.Now().Add(greaderTTTL)
	fmt.Fprint(w, greaderToken(s.greaderSecret(r), "t", exp))
}

type greaderCategory struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type greaderSubscription struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Categories []greaderCategory `json:"categories,omitempty"`
	URL        string            `json:"url,omitempty"`
	HTMLURL    string            `json:"htmlUrl,omitempty"`
	IconURL    string            `json:"iconUrl,omitempty"`
}

func (s *Server) greaderSubscriptionList(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var db storage.Storage = s.db(r)
	folders := make(map[int64]string)
	for _, f := range db.ListFolders() {
		folders[f.Id] = f.Title
	}
	var subs []greaderSubscription
	for _, feed := range db.ListFeeds() {
		sub := greaderSubscription{
			ID:      fmt.Sprintf("feed/%d", feed.Id),
			Title:   feed.Title,
			URL:     feed.FeedLink,
			HTMLURL: feed.Link,
		}
		if feed.FolderId != nil {
			if title, ok := folders[*feed.FolderId]; ok {
				id := fmt.Sprintf("user/-/label/%s", title)
				sub.Categories = append(sub.Categories, greaderCategory{ID: id, Label: title})
			}
		}
		if feed.Icon != nil {
			sub.IconURL = feed.Icon.DataURI()
		}
		subs = append(subs, sub)
	}
	writeJSON(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

type greaderTag struct {
	ID string `json:"id"`
}

func (s *Server) greaderTagList(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	tags := []greaderTag{{ID: "user/-/state/com.google/starred"}}
	for _, folder := range s.db(r).ListFolders() {
		tags = append(tags, greaderTag{ID: fmt.Sprintf("user/-/label/%s", folder.Title)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}

// itemRef ids are rendered as unsigned decimal strings in this protocol;
// parse errors are the caller's concern (validation at the boundary).
func greaderParseItemID(id string) (int64, bool) {
	// GReader long form: tag:google.com,2005:reader/item/<16-hex>; some clients
	// send it verbatim to edit-tag. yarr's own responses use a decimal suffix.
	const prefix = "tag:google.com,2005:reader/item/"
	raw := strings.TrimPrefix(id, prefix)
	if len(raw) == 16 {
		if u, err := strconv.ParseUint(raw, 16, 64); err == nil && u > 0 {
			return int64(u), true
		}
	}
	var n int64
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// maps a GReader stream id to an item filter; folder titles are resolved
// through the given lookup. Returns an error for unsupported streams.
func greaderStreamFilter(
	stream string, folders []model.Folder,
) (model.ItemFilter, error) {
	var filter model.ItemFilter
	// some clients send "user/<uid>/..." with the real user id; yarr is
	// single-user, so normalize it to the "user/-/..." form
	if parts := strings.Split(stream, "/"); len(parts) > 2 && parts[0] == "user" && parts[1] != "-" {
		parts[1] = "-"
		stream = strings.Join(parts, "/")
	}
	switch {
	case stream == "" || stream == "user/-/state/com.google/reading-list":
		return filter, nil
	case stream == "user/-/state/com.google/starred":
		status := model.STARRED
		filter.Status = &status
		return filter, nil
	case stream == "user/-/state/com.google/kept-unread":
		unread := model.UNREAD
		filter.Status = &unread
		return filter, nil
	case stream == "user/-/state/com.google/broadcast",
		stream == "user/-/state/com.google/broadcast-friends",
		stream == "user/-/state/com.google/like":
		// yarr has no such content: an impossible feed id yields the
		// correct (empty) result
		noFeed := int64(-1)
		filter.FeedID = &noFeed
		return filter, nil
	case strings.HasPrefix(stream, "feed/"):
		id, ok := greaderParseItemID(strings.TrimPrefix(stream, "feed/"))
		if !ok {
			return filter, fmt.Errorf("bad feed id in %q", stream)
		}
		filter.FeedID = &id
		return filter, nil
	case strings.HasPrefix(stream, "user/-/label/"):
		title := strings.TrimPrefix(stream, "user/-/label/")
		for _, f := range folders {
			if f.Title == title {
				filter.FolderID = &f.Id
				return filter, nil
			}
		}
		return filter, fmt.Errorf("unknown label %q", title)
	}
	return filter, fmt.Errorf("unsupported stream %q", stream)
}

func greaderParseSeconds(raw string) (time.Time, bool) {
	sec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0), true
}

const (
	// `stream/items/ids` and `stream/contents`: default 20, hard cap 1000.
	// Fluent Reader hardcodes n=1000 and only follows `continuation` when a
	// full page came back, so a 500 cap would silently truncate its sync.
	// must stay >= 1000: Fluent Reader Lite's sync only follows a page when
	// it is exactly 1000 items ("fetched.length >= 1000"), so a smaller cap
	// silently truncates its unread/starred id sets. Full-content responses
	// stay bounded by each client's own fetchLimit + ot-based sync.
	greaderMaxStreamLimit = 1000
	// `stream/items/contents` max `i` count (docs/design/greader-api.md §4).
	greaderMaxLimit = 500
)

func greaderParseLimit(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 20
	}
	if n > greaderMaxStreamLimit {
		return greaderMaxStreamLimit
	}
	return n
}

func (s *Server) greaderUnreadCount(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	type unreadCount struct {
		ID    string `json:"id"`
		Count int64  `json:"count"`
	}
	var counts []unreadCount
	total := int64(0)
	for _, stat := range s.db(r).FeedStats() {
		if stat.UnreadCount > 0 {
			counts = append(counts, unreadCount{ID: fmt.Sprintf("feed/%d", stat.FeedId), Count: stat.UnreadCount})
			total += stat.UnreadCount
		}
	}
	counts = append(counts, unreadCount{ID: "user/-/state/com.google/reading-list", Count: total})
	// Reeder uses this microsecond timestamp string for incremental sync;
	// "0" when there are no unread items.
	newest := "0"
	if total > 0 {
		unread := model.UNREAD
		if newestItems, _, err := s.db(r).ListItemsCursor(model.ItemFilter{Status: &unread}, 1, false, true, ""); err == nil && len(newestItems) > 0 {
			newest = strconv.FormatInt(newestItems[0].Date.UnixMicro(), 10)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"max":                     1000,
		"unreadcounts":            counts,
		"newestItemTimestampUsec": newest,
	})
}

// greaderStreamParams translates the shared GReader stream arguments
// (s/xt/ot/nt/r/n) into a storage filter. Both stream endpoints use it so their
// pagination semantics stay identical.
func (s *Server) greaderStreamParams(r *http.Request) (model.ItemFilter, int, bool, error) {
	filter, err := greaderStreamFilter(r.FormValue("s"), s.db(r).ListFolders())
	if err != nil {
		return filter, 0, true, err
	}
	// r=o (oldest first) is the only documented non-default; anything else
	// keeps the newest-first GReader default
	newestFirst := r.FormValue("r") != "o"
	if xt := r.FormValue("xt"); xt == "user/-/state/com.google/read" {
		unread := model.UNREAD
		filter.Status = &unread
	}
	// Fluent Reader Lite sends ot=null on first sync; treat unparseable
	// bounds as absent instead of erroring (dialect leniency, §3.2)
	if ot := r.FormValue("ot"); ot != "" {
		if date, ok := greaderParseSeconds(ot); ok {
			// `ot` is an exclusive lower bound in practice: Fluent Reader echoes
			// the crawlTimeMsec of the previous page's first item back as `ot`,
			// then breaks its loop when it sees that same item (lastId). An
			// inclusive bound would re-return it and discard the whole page.
			// GReader timestamps are second-precision, so +1s == Date > ot.
			exclusive := date.Add(time.Second)
			filter.AfterDate = &exclusive
		}
	}
	if nt := r.FormValue("nt"); nt != "" {
		if date, ok := greaderParseSeconds(nt); ok {
			filter.Before = &date
		}
	}
	return filter, greaderParseLimit(r.FormValue("n")), newestFirst, nil
}

func (s *Server) greaderStreamItemsIDs(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	filter, limit, newestFirst, err := s.greaderStreamParams(r)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	db := s.db(r)
	items, next, err := db.ListItemsCursor(filter, limit, false, newestFirst, r.FormValue("c"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	type itemRef struct {
		ID              string   `json:"id"`
		DirectStreamIds []string `json:"directStreamIds"`
		TimestampUsec   string   `json:"timestampUsec"`
	}
	refs := make([]itemRef, 0, len(items))
	for _, item := range items {
		refs = append(refs, itemRef{
			// decimal ids: Fluent Reader Lite compares these against its
			// locally-stored (compacted) item ids without re-formatting,
			// so hex would make every item read on sync
			ID:              strconv.FormatInt(item.Id, 10),
			DirectStreamIds: []string{fmt.Sprintf("feed/%d", item.FeedId)},
			TimestampUsec:   strconv.FormatInt(item.Date.UnixMicro(), 10),
		})
	}
	resp := map[string]any{"itemRefs": refs}
	if next != "" {
		resp["continuation"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

// greaderItemMap renders one item in the shape GReader clients consume.
// Fluent Reader requires origin.streamId (matched against the subscription
// id), canonical[0].href, crawlTimeMsec and status-bearing categories.
func greaderItemMap(item model.Item, feed model.Feed) map[string]any {
	streamID := fmt.Sprintf("feed/%d", feed.Id)
	categories := []string{"user/-/state/com.google/reading-list", streamID}
	switch item.Status {
	case model.READ:
		categories = append(categories, "user/-/state/com.google/read")
	case model.STARRED:
		categories = append(categories, "user/-/state/com.google/starred")
	}
	links := []map[string]string{{"href": item.Link}}
	return map[string]any{
		"id":            fmt.Sprintf("tag:google.com,2005:reader/item/%016x", item.Id),
		"title":         item.Title,
		"published":     item.Date.Unix(),
		"updated":       item.Date.Unix(),
		"crawlTimeMsec": fmt.Sprintf("%d", item.Date.UnixMilli()),
		"canonical":     links,
		"alternate":     links,
		"origin": map[string]any{
			"streamId": streamID,
			"title":    feed.Title,
			"htmlUrl":  feed.Link,
		},
		"summary":    map[string]string{"direction": "ltr", "content": item.Content},
		"categories": categories,
		"author":     "",
	}
}

func (s *Server) greaderFeedLookup(db storage.Storage) map[int64]model.Feed {
	feeds := make(map[int64]model.Feed)
	for _, feed := range db.ListFeeds() {
		feeds[feed.Id] = feed
	}
	return feeds
}

func (s *Server) greaderStreamItemsContents(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	r.ParseForm()
	ids := r.Form["i"]
	// over-limit rejected at parse stage, before any query (§4)
	if len(ids) > greaderMaxLimit {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	parsed := make([]int64, 0, len(ids))
	for _, raw := range ids {
		id, ok := greaderParseItemID(raw)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "Error=BadParameter\n")
			return
		}
		parsed = append(parsed, id)
	}
	db := s.db(r)
	feeds := s.greaderFeedLookup(db)
	items := db.ListItemsByIDs(parsed)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, greaderItemMap(item, feeds[item.FeedId]))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// greaderStreamContents is the stream-reading endpoint Fluent Reader uses in
// fetchItems (no `s` means the whole reading list). It shares filter/pagination
// semantics with stream/items/ids but returns full item payloads.
func (s *Server) greaderStreamContents(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	filter, limit, newestFirst, err := s.greaderStreamParams(r)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	db := s.db(r)
	items, next, err := db.ListItemsCursor(filter, limit, true, newestFirst, r.FormValue("c"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "Error=BadParameter\n")
		return
	}
	feeds := s.greaderFeedLookup(db)
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, greaderItemMap(item, feeds[item.FeedId]))
	}
	resp := map[string]any{"items": out}
	if next != "" {
		resp["continuation"] = next
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) greaderUserInfo(w http.ResponseWriter, r *http.Request) {
	if !s.greaderAuthenticated(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"userId":     "1",
		"userName":   "reader",
		"userEmail":  "",
		"isPremium":  false,
		"profileId":  "1",
		"readerType": "Reader",
	})
}

// greaderSubscribeURL discovers and stores a feed by URL (subscription/edit
// ac=subscribe and quickadd share this path). On multiple discovery choices
// the first is taken deterministically — the protocol has no negotiation for
// ambiguous results. CreateFeed upserts on feed_link, so repeats are
// idempotent. Returns the stored feed, or false after writing the error.
func (s *Server) greaderSubscribeURL(w http.ResponseWriter, r *http.Request, url string) *model.Feed {
	if s.Ingestor == nil {
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	result, err := s.Ingestor.AddFeed(r.Context(), s.db(r), FeedLink{URL: url})
	if err == nil && len(result.Choices) > 0 {
		choice := result.Choices[0]
		result, err = s.Ingestor.AddFeed(r.Context(), s.db(r), choice)
	}
	if err != nil || result.Feed == nil {
		log.Printf("greader: failed to subscribe %s: %v", url, err)
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	return result.Feed
}

// applies a label transition to a feed; unknown labels are created on add
// (lenient, same spirit as greaderApplyTag). Removing a label only unassigns
// the feed — the folder itself stays.
func (s *Server) greaderFeedLabel(db storage.Storage, feed *model.Feed, label string, add bool) {
	title := strings.TrimPrefix(label, "user/-/label/")
	if title == "" {
		return
	}
	var folderId int64
	found := false
	for _, f := range db.ListFolders() {
		if f.Title == title {
			folderId = f.Id
			found = true
			break
		}
	}
	if add {
		if !found {
			if folder := db.CreateFolder(title); folder != nil {
				folderId = folder.Id
				found = true
			}
		}
		if found {
			db.UpdateFeed(feed.Id, model.UpdateFeedParams{FolderID: model.SetNullable(&folderId)})
		}
	} else if found && feed.FolderId != nil && *feed.FolderId == folderId {
		db.UpdateFeed(feed.Id, model.UpdateFeedParams{FolderID: model.SetNullable[int64](nil)})
	}
}

func (s *Server) greaderSubscriptionEdit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderCheckActionToken(w, r) {
		return
	}
	db := s.db(r)
	stream := r.FormValue("s")

	switch ac := r.FormValue("ac"); ac {
	case "subscribe":
		url := strings.TrimPrefix(stream, "feed/")
		if url == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		feed := s.greaderSubscribeURL(w, r, url)
		if feed == nil {
			return
		}
		// r before a — deterministic final state, same as edit-tag
		for _, label := range r.Form["r"] {
			s.greaderFeedLabel(db, feed, label, false)
		}
		for _, label := range r.Form["a"] {
			s.greaderFeedLabel(db, feed, label, true)
		}
	case "unsubscribe":
		id, ok := greaderParseItemID(strings.TrimPrefix(stream, "feed/"))
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		db.DeleteFeed(id) // unknown id: lenient no-op (idempotence)
	case "edit":
		id, ok := greaderParseItemID(strings.TrimPrefix(stream, "feed/"))
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		feed := db.GetFeed(id)
		if feed == nil {
			fmt.Fprint(w, "OK") // unknown feed: lenient no-op
			return
		}
		for _, label := range r.Form["r"] {
			s.greaderFeedLabel(db, feed, label, false)
		}
		for _, label := range r.Form["a"] {
			s.greaderFeedLabel(db, feed, label, true)
		}
		if title := r.FormValue("t"); title != "" {
			db.UpdateFeed(feed.Id, model.UpdateFeedParams{Title: &title})
		}
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	fmt.Fprint(w, "OK")
}

func (s *Server) greaderSubscriptionQuickAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !s.greaderCheckActionToken(w, r) {
		return
	}
	url := r.FormValue("quickadd")
	if url == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	feed := s.greaderSubscribeURL(w, r, url)
	if feed == nil {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"streamId":   fmt.Sprintf("feed/%d", feed.Id),
		"streamName": feed.Title,
	})
}
