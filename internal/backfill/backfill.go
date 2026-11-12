// Package backfill re-parses stored response bodies for records that were
// saved with zero token usage (e.g. streaming responses misrouted by an older
// proxy build) and recalculates their cost.
package backfill

import (
	"log"

	"github.com/lanesket/llm.log/internal/pricing"
	"github.com/lanesket/llm.log/internal/provider"
	"github.com/lanesket/llm.log/internal/provider/wire"
	"github.com/lanesket/llm.log/internal/storage"
)

// batchLimit caps how many candidate rows are loaded per pass so one giant
// corpus never pins memory.
const batchLimit = 200

// Store is the storage subset backfill needs.
type Store interface {
	ListUnparsed(afterID int64, limit int) ([]storage.Record, error)
	UpdateUsage(id int64, u storage.UsageUpdate) error
}

// Run re-parses every zero-usage record with a stored response body and
// updates usage + cost in place. Records that yield no usage (unknown
// provider, body without usage data) are skipped and the cursor walks past
// them, so a few unfixable rows never block the scan.
// Returns the number of records fixed.
func Run(store Store, prices *pricing.DB) (int, error) {
	if store == nil {
		return 0, nil
	}
	fixed := 0
	var afterID int64
	for {
		records, err := store.ListUnparsed(afterID, batchLimit)
		if err != nil {
			return fixed, err
		}
		if len(records) == 0 {
			return fixed, nil
		}
		fixed += fixBatch(store, prices, records)
		afterID = records[len(records)-1].ID
		if len(records) < batchLimit {
			return fixed, nil
		}
	}
}

func fixBatch(store Store, prices *pricing.DB, records []storage.Record) int {
	fixed := 0
	for _, rec := range records {
		result, ok := parseRecord(rec)
		if !ok {
			continue
		}
		var cost *float64
		if prices != nil {
			name := rec.Provider
			model := prices.Normalize(name, rec.Model)
			cost = prices.Cost(name, model, result, 1.0, false)
		}
		err := store.UpdateUsage(rec.ID, storage.UsageUpdate{
			InputTokens:      result.InputTokens,
			OutputTokens:     result.OutputTokens,
			CacheReadTokens:  result.CacheReadTokens,
			CacheWriteTokens: result.CacheWriteTokens,
			Streaming:        wire.LooksLikeSSE(rec.ResponseBody) || rec.Streaming,
			TotalCost:        cost,
		})
		if err != nil {
			log.Printf("backfill: record %d: update failed: %v", rec.ID, err)
			continue
		}
		fixed++
	}
	return fixed
}

// parseRecord recovers usage from a stored response body using the wire
// format that matches the provider and endpoint recorded on the request.
func parseRecord(rec storage.Record) (*wire.Result, bool) {
	prov, ok := provider.ByName(rec.Provider)
	if !ok {
		log.Printf("backfill: record %d: unknown provider %q", rec.ID, rec.Provider)
		return nil, false
	}
	format := provider.ResolveFormat(prov, rec.Endpoint)
	result, err := parseBody(format, rec.ResponseBody)
	if err != nil {
		log.Printf("backfill: record %d: parse failed: %v", rec.ID, err)
		return nil, false
	}
	if result.InputTokens == 0 && result.OutputTokens == 0 {
		return nil, false
	}
	return result, true
}

// parseBody routes a body to the stream or JSON parser by content sniffing,
// mirroring how the fixed proxy handles it.
func parseBody(format wire.Format, body []byte) (*wire.Result, error) {
	if wire.LooksLikeSSE(body) {
		return format.ParseStream(wire.ParseSSE(body))
	}
	return format.Parse(body)
}
