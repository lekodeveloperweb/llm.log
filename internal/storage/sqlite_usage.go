package storage

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// UsageUpdate carries re-parsed token usage for an existing record. A nil
// TotalCost leaves the stored cost untouched.
type UsageUpdate struct {
	InputTokens      int
	OutputTokens     int
	CacheReadTokens  int
	CacheWriteTokens int
	Streaming        bool
	TotalCost        *float64
}

// ListUnparsed returns successful records that were stored with zero token
// usage but still have a response body, with id > afterID, ascending — the
// candidates for re-parsing after a wire-format parse bug is fixed. The
// cursor lets callers skip past unfixable rows without re-reading them.
// Bodies are decompressed.
func (s *SQLite) ListUnparsed(afterID int64, limit int) ([]Record, error) {
	rows, err := s.db.Query(`
		SELECT r.id, r.timestamp, r.provider, r.model, r.endpoint, r.source,
			r.input_tokens, r.output_tokens, r.cache_read_tokens, r.cache_write_tokens,
			r.total_cost, r.duration_ms, r.streaming, r.status_code, b.response_body
		FROM requests r JOIN bodies b ON r.id = b.request_id
		WHERE r.input_tokens = 0 AND r.output_tokens = 0
			AND r.status_code >= 200 AND r.status_code < 400
			AND b.response_body IS NOT NULL AND r.id > ?
		ORDER BY r.id ASC LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list unparsed records: %w", err)
	}
	defer rows.Close()

	var out []Record
	for rows.Next() {
		var rec Record
		var ts string
		var cost sql.NullFloat64
		var streaming int
		var respBody []byte
		if err := rows.Scan(&rec.ID, &ts, &rec.Provider, &rec.Model, &rec.Endpoint, &rec.Source,
			&rec.InputTokens, &rec.OutputTokens, &rec.CacheReadTokens, &rec.CacheWriteTokens,
			&cost, &rec.DurationMs, &streaming, &rec.StatusCode, &respBody); err != nil {
			return nil, fmt.Errorf("scan unparsed record: %w", err)
		}
		rec.Timestamp, err = time.Parse(time.RFC3339, ts)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp for record %d: %w", rec.ID, err)
		}
		rec.Streaming = streaming == 1
		if cost.Valid {
			rec.TotalCost = &cost.Float64
		}
		if rec.ResponseBody, err = decompress(respBody); err != nil {
			return nil, fmt.Errorf("decompress response body for record %d: %w", rec.ID, err)
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpdateUsage persists re-parsed token usage (and optionally cost) for a record.
func (s *SQLite) UpdateUsage(id int64, u UsageUpdate) error {
	streaming := 0
	if u.Streaming {
		streaming = 1
	}
	cols := []string{
		"input_tokens = ?", "output_tokens = ?",
		"cache_read_tokens = ?", "cache_write_tokens = ?", "streaming = ?",
	}
	args := []any{u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, streaming}
	if u.TotalCost != nil {
		cols = append(cols, "total_cost = ?")
		args = append(args, *u.TotalCost)
	}
	args = append(args, id)
	stmt := fmt.Sprintf("UPDATE requests SET %s WHERE id = ?", strings.Join(cols, ", "))
	if _, err := s.db.Exec(stmt, args...); err != nil {
		return fmt.Errorf("update usage for record %d: %w", id, err)
	}
	return nil
}
