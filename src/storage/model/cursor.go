package model

import (
	"encoding/base64"
	"fmt"
	"strconv"
)

// continuation cursor for GReader-style paginated streams:
// base64url("<item_id>") — see docs/design/greader-api.md §4.
// The (date, id) tuple is resolved from the stored row via subquery,
// avoiding cross-backend datetime text-binding discrepancies.

func EncodeCursor(id int64) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d", id)))
}

func DecodeCursor(cursor string) (int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("malformed cursor: %w", err)
	}
	id, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("malformed cursor id: %q", string(raw))
	}
	return id, nil
}
