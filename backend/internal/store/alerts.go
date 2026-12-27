package store

import (
	"context"
	"regexp"
	"strings"
	"time"
)

// Alerts the user marked as read (migration 0013).

// ReadAlertIDs is the set of alert ids that are marked as read.
func (q Q) ReadAlertIDs(ctx context.Context) (map[string]bool, error) {
	rows, err := q.db.Query(ctx, `SELECT id FROM read_alerts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkAlertsRead marks the ids as read; ids already read keep their time.
func (q Q) MarkAlertsRead(ctx context.Context, ids []string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := exec(ctx, q.db, `INSERT INTO read_alerts (id, read_at) SELECT unnest($1::text[]), $2 ON CONFLICT (id) DO NOTHING`, ids, now)
	return err
}

var (
	// a number that stands alone: the digits of a name ("local-2") stay
	standaloneNumber = regexp.MustCompile(`(^|[\s(~])\d+(?:[.,]\d+)*\b`)
	resetsTail       = regexp.MustCompile(`\s+and resets in\b.*$`)
)

// ProblemIdentity is what makes a worker problem "the same problem": its code and its message
// without the numbers that change from one heartbeat to the next ("3.2 GB free", "resets in 2h 5m").
func ProblemIdentity(code, message string) string {
	m := resetsTail.ReplaceAllString(message, "")
	m = standaloneNumber.ReplaceAllString(m, "$1")
	return code + "|" + strings.Join(strings.Fields(m), " ")
}
