package agent

import (
	"encoding/json"
)

type listPageArgs struct {
	Limit  *int `json:"limit"`
	Cursor int  `json:"cursor"`
}

func paginate[T any](args json.RawMessage, rows []T) Result {
	var page listPageArgs
	if json.Unmarshal(args, &page) != nil || page.Cursor < 0 || page.Cursor > len(rows) || page.Limit != nil && (*page.Limit < 1 || *page.Limit > 1000) {
		return invalidArguments("Use a limit from 1 to 1000 and a cursor returned by the previous page.")
	}
	if page.Limit == nil && page.Cursor == 0 {
		return Result{Value: rows, UntrustedData: untrustedProjectDataNote}
	}
	limit := 100
	if page.Limit != nil {
		limit = *page.Limit
	}
	end := min(len(rows), page.Cursor+limit)
	out := map[string]any{"items": rows[page.Cursor:end]}
	if end < len(rows) {
		out["next_cursor"] = end
	}
	return Result{Value: out, UntrustedData: untrustedProjectDataNote}
}
