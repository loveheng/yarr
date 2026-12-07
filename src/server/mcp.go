package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nkanaev/yarr/src/content/htmlutil"
	"github.com/nkanaev/yarr/src/storage"
	"github.com/nkanaev/yarr/src/storage/model"
)

// MCP protocol facade: exposes yarr's storage as MCP tools over Streamable
// HTTP, so AI clients can triage feeds without the web UI. Authenticated with
// the derived account key (md5(username:password), same value as the Fever
// API key) as a Bearer token: the raw password never travels, and rotating
// the password rotates the key automatically. yarr without credentials keeps
// the facade disabled (404): never expose an anonymous write surface.

func (s *Server) mcpHandler() http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "yarr", Version: "1.0.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_subscriptions",
		Description: "list all feed subscriptions: id, title, url (tab-separated)",
	}, s.mcpListSubscriptions)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_unread_count",
		Description: "unread item counts per feed: feed_id, count, title",
	}, s.mcpUnreadCount)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_items",
		Description: "fetch items with text snippets (or full content); filter by feed, keyword, unread status and/or publication date",
	}, s.mcpGetItems)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "mark_item_read",
		Description: "mark a single item as read by numeric item id",
	}, s.mcpMarkRead)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "mark_items_read",
		Description: "mark multiple items as read by numeric item ids (batch)",
	}, s.mcpMarkItemsRead)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "star_item",
		Description: "star or unstar a single item by numeric item id (unstarred items become unread)",
	}, s.mcpStarItem)
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
}

// mcpGuard gates the MCP facade with the derived account key
// (md5(username:password) — same value as the Fever API key). Disabled (404)
// when yarr runs without credentials: never expose an anonymous write surface.
func (s *Server) mcpGuard(next http.Handler) http.Handler {
	if s.Auth == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		})
	}
	expected := "Bearer " + s.Auth.FeverAPIKey(nil) // r is unused by the key derivation
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != expected {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "Unauthorized\n")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// mcpStorage yields the storage for MCP tool handlers. MCP tools have no
// HTTP request; the single-tenant provider ignores it.
func (s *Server) mcpStorage() storage.Storage {
	return s.Storage.GetStorage(nil)
}

func (s *Server) mcpListSubscriptions(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	var sb strings.Builder
	for _, f := range s.mcpStorage().ListFeeds() {
		fmt.Fprintf(&sb, "%d\t%s\t%s\n", f.Id, f.Title, f.Link)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sb.String()}}}, nil, nil
}

func (s *Server) mcpUnreadCount(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	feeds := s.mcpStorage().ListFeeds()
	titles := make(map[int64]string, len(feeds))
	for _, f := range feeds {
		titles[f.Id] = f.Title
	}
	var sb strings.Builder
	for _, st := range s.mcpStorage().FeedStats() {
		if st.UnreadCount > 0 {
			fmt.Fprintf(&sb, "%d\t%s\t%d\n", st.FeedId, titles[st.FeedId], st.UnreadCount)
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sb.String()}}}, nil, nil
}

type mcpGetItemsArgs struct {
	FeedID      int64  `json:"feed_id,omitempty" jsonschema:"numeric feed id to filter"`
	Search      string `json:"search,omitempty" jsonschema:"keyword search"`
	UnreadOnly  bool   `json:"unread_only,omitempty" jsonschema:"only return unread items"`
	Since       string `json:"since,omitempty" jsonschema:"only items published on/after this date (YYYY-MM-DD or RFC3339)"`
	FullContent bool   `json:"full_content,omitempty" jsonschema:"return full item content instead of a 500-char snippet"`
	Limit       int    `json:"limit,omitempty" jsonschema:"max items to return, default 100"`
}

func (s *Server) mcpGetItems(ctx context.Context, req *mcp.CallToolRequest, args mcpGetItemsArgs) (*mcp.CallToolResult, any, error) {
	var filter model.ItemFilter
	if args.FeedID != 0 {
		filter.FeedID = &args.FeedID
	}
	if args.Search != "" {
		filter.Search = &args.Search
	}
	if args.UnreadOnly {
		unread := model.UNREAD
		filter.Status = &unread
	}
	if args.Since != "" {
		var after time.Time
		var err error
		for _, layout := range []string{"2006-01-02", time.RFC3339} {
			if after, err = time.Parse(layout, args.Since); err == nil {
				break
			}
		}
		if err != nil {
			return nil, nil, fmt.Errorf("invalid since %q: use YYYY-MM-DD or RFC3339", args.Since)
		}
		filter.AfterDate = &after
	}
	limit := args.Limit
	if limit < 1 {
		limit = 100
	}
	items := s.mcpStorage().ListItems(filter, limit, true, true)
	var sb strings.Builder
	for _, it := range items {
		snippet := htmlutil.ExtractText(it.Content)
		if !args.FullContent && len(snippet) > 500 {
			snippet = snippet[:500] + "…"
		}
		fmt.Fprintf(&sb, "%d\t%d\t%s\t%s\t%s\n%s\n---\n",
			it.Id, it.FeedId, it.Date.Format("2006-01-02"), it.Title, it.Link, snippet)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sb.String()}}}, nil, nil
}

type mcpItemArgs struct {
	ItemID int64 `json:"item_id" jsonschema:"numeric item id as returned by get_items"`
}

func (s *Server) mcpMarkRead(ctx context.Context, req *mcp.CallToolRequest, args mcpItemArgs) (*mcp.CallToolResult, any, error) {
	read := model.READ
	if !s.mcpStorage().UpdateItem(args.ItemID, model.UpdateItemParams{Status: &read}) {
		return nil, nil, fmt.Errorf("item %d not found", args.ItemID)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("marked read: %d", args.ItemID)}}}, nil, nil
}

type mcpMarkItemsReadArgs struct {
	ItemIDs []int64 `json:"item_ids" jsonschema:"numeric item ids to mark as read"`
}

func (s *Server) mcpMarkItemsRead(ctx context.Context, req *mcp.CallToolRequest, args mcpMarkItemsReadArgs) (*mcp.CallToolResult, any, error) {
	read := model.READ
	marked := 0
	for _, id := range args.ItemIDs {
		if s.mcpStorage().UpdateItem(id, model.UpdateItemParams{Status: &read}) {
			marked++
		}
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("marked %d of %d items read", marked, len(args.ItemIDs))}}}, nil, nil
}

type mcpStarArgs struct {
	ItemID  int64 `json:"item_id" jsonschema:"numeric item id as returned by get_items"`
	Starred bool  `json:"starred" jsonschema:"true to star, false to unstar (unstarred items become unread)"`
}

func (s *Server) mcpStarItem(ctx context.Context, req *mcp.CallToolRequest, args mcpStarArgs) (*mcp.CallToolResult, any, error) {
	status := model.STARRED
	if !args.Starred {
		status = model.UNREAD
	}
	if !s.mcpStorage().UpdateItem(args.ItemID, model.UpdateItemParams{Status: &status}) {
		return nil, nil, fmt.Errorf("item %d not found", args.ItemID)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf("starred=%v: %d", args.Starred, args.ItemID)}}}, nil, nil
}
