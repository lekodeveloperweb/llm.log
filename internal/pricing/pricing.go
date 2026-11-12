package pricing

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lanesket/llm.log/internal/provider/wire"
	"github.com/lanesket/llm.log/internal/storage"
)

const (
	sourceURL   = "https://raw.githubusercontent.com/pydantic/genai-prices/main/prices/data.json"
	cacheFile   = "prices.json"
	maxCacheAge = 24 * time.Hour
)

// providerJSON / modelJSON are used when re-serializing prices.json
type providerJSON struct {
	ID     string      `json:"id"`
	Models []modelJSON `json:"models"`
}
type modelJSON struct {
	ID     string      `json:"id"`
	Prices interface{} `json:"prices"`
}

// Price holds per-token pricing for a model.
type Price struct {
	InputPerMTok       float64
	OutputPerMTok      float64
	CacheReadPerMTok   float64
	CacheWritePerMTok  float64
	AudioInputPerMTok  float64
	AudioOutputPerMTok float64
}

// DB is the pricing database.
type DB struct {
	mu     sync.RWMutex
	prices map[string]*Price // key: model ID (e.g. "claude-sonnet-4-6")
	dir    string
}

// NewDB creates a pricing DB, loading from cache.
func NewDB(dataDir string) *DB {
	db := &DB{
		prices: make(map[string]*Price),
		dir:    dataDir,
	}
	db.loadCache()
	return db
}

// Normalize returns a canonical model name in "vendor/model" format.
// The vendor is extracted from the model string (e.g. "anthropic/claude-...")
// or falls back to the gateway name for direct API calls.
func (db *DB) Normalize(gateway, model string) string {
	db.mu.RLock()
	defer db.mu.RUnlock()

	vendor := gateway
	if i := strings.LastIndex(model, "/"); i >= 0 {
		vendor = model[:i]
	}

	if key := db.lookupKey(model); key != "" {
		return vendor + "/" + key
	}

	bare := model
	if i := strings.LastIndex(model, "/"); i >= 0 {
		bare = model[i+1:]
	}
	return vendor + "/" + bare
}

// webSearchCostPerRequest is the flat per-search cost for Anthropic web search.
// Ref: https://platform.claude.com/docs/en/about-claude/pricing#web-search-tool
const webSearchCostPerRequest = 0.01 // $10 per 1,000 searches

// Cost calculates the cost for a request. Returns nil if model not found.
// multiplier applies to all token costs (0 = none). cacheTTL1h switches
// cache write rate from 1.25x to 2x input price (Anthropic 1-hour TTL).
func (db *DB) Cost(providerName, model string, r *wire.Result, multiplier float64, cacheTTL1h bool) *float64 {
	db.mu.RLock()
	defer db.mu.RUnlock()

	key := db.lookupKey(model)
	if key == "" {
		return nil
	}
	p := db.prices[key]

	cost := db.calculateCost(p, float64(r.InputTokens-r.CacheReadTokens-r.CacheWriteTokens),
		float64(r.OutputTokens), r.CacheReadTokens, r.CacheWriteTokens,
		r.AudioInputTokens, r.AudioOutputTokens, r.WebSearchRequests,
		multiplier, cacheTTL1h)
	return &cost
}

// calculateCost is the shared cost computation used by both Cost() and
// BackfillCosts(). uncachedInput is already (input - cacheRead - cacheWrite).
func (db *DB) calculateCost(p *Price, uncachedInput float64, textOutput float64,
	cacheReadTokens, cacheWriteTokens, audioInput, audioOutput, webSearchRequests int,
	multiplier float64, cacheTTL1h bool,
) float64 {
	textInput := uncachedInput
	if p.AudioInputPerMTok > 0 && audioInput > 0 {
		textInput = max(0, uncachedInput-float64(audioInput))
	}
	if p.AudioOutputPerMTok > 0 && audioOutput > 0 {
		textOutput = max(0, textOutput-float64(audioOutput))
	}

	cacheWriteRate := p.CacheWritePerMTok
	if cacheTTL1h && p.InputPerMTok > 0 {
		cacheWriteRate = p.InputPerMTok * 2.0
	}

	cost := textInput*p.InputPerMTok/1_000_000 +
		textOutput*p.OutputPerMTok/1_000_000 +
		float64(cacheReadTokens)*p.CacheReadPerMTok/1_000_000 +
		float64(cacheWriteTokens)*cacheWriteRate/1_000_000 +
		float64(audioInput)*p.AudioInputPerMTok/1_000_000 +
		float64(audioOutput)*p.AudioOutputPerMTok/1_000_000

	if multiplier != 1.0 {
		cost *= multiplier
	}

	cost += float64(webSearchRequests) * webSearchCostPerRequest

	return cost
}

// lookupKey finds the best matching pricing key for a model name.
// Strategies: exact → prefix → token set (handles reordered names like OpenRouter).
func (db *DB) lookupKey(model string) string {
	bare := model
	if i := strings.LastIndex(model, "/"); i >= 0 {
		bare = model[i+1:]
	}

	n := norm(bare)

	// Exact match (normalized)
	for key := range db.prices {
		if norm(key) == n {
			return key
		}
	}

	// Longest prefix match (normalized) for versioned models.
	// The character after the prefix must be a separator to avoid
	// e.g. "gpt-4o" matching "gpt-4" pricing.
	var best string
	var bestLen int
	for key := range db.prices {
		nk := norm(key)
		if len(n) > len(nk) && n[:len(nk)] == nk && n[len(nk)] == '-' && len(nk) > bestLen {
			best = key
			bestLen = len(nk)
		}
	}
	if best != "" {
		return best
	}

	// Token set match: all tokens of pricing key must appear in model tokens.
	// Picks the key with the most tokens to avoid short false matches.
	modelToks := tokenize(n)
	for key := range db.prices {
		keyToks := tokenize(norm(key))
		if len(keyToks) > bestLen && subset(keyToks, modelToks) {
			best = key
			bestLen = len(keyToks)
		}
	}
	return best
}

var normReplacer = strings.NewReplacer(".", "-", "_", "-")

// norm canonicalizes model name separators for fuzzy matching.
func norm(s string) string {
	return normReplacer.Replace(s)
}

func tokenize(s string) map[string]bool {
	m := make(map[string]bool)
	for _, t := range strings.Split(s, "-") {
		if t != "" {
			m[t] = true
		}
	}
	return m
}

func subset(sub, super map[string]bool) bool {
	for k := range sub {
		if !super[k] {
			return false
		}
	}
	return true
}

// httpClient bypasses system proxy to avoid routing through our own MITM proxy,
// which would cause an infinite loop when fetching pricing data.
var httpClient = &http.Client{
	Timeout: 15 * time.Second,
	Transport: &http.Transport{
		Proxy: nil,
	},
}

// Update fetches fresh pricing data from the source.
func (db *DB) Update() error {
	log.Printf("fetching pricing data from %s", sourceURL)

	resp, err := httpClient.Get(sourceURL)
	if err != nil {
		return fmt.Errorf("fetch prices: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("fetch prices: status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read prices: %w", err)
	}

	if err := db.parse(data); err != nil {
		return err
	}

	// Serialize the merged prices (upstream + local) back to the cache file.
	cachePath := filepath.Join(db.dir, cacheFile)
	cacheData, err := db.marshal()
	if err != nil {
		return fmt.Errorf("marshal prices: %w", err)
	}
	if err := os.WriteFile(cachePath, cacheData, 0644); err != nil {
		log.Printf("warning: failed to cache pricing data: %v", err)
	}

	log.Printf("loaded %d model prices", len(db.prices))
	return nil
}

// UpdateIfStale updates pricing if cache is older than maxCacheAge.
func (db *DB) UpdateIfStale() {
	cachePath := filepath.Join(db.dir, cacheFile)
	info, err := os.Stat(cachePath)
	if err != nil || time.Since(info.ModTime()) > maxCacheAge {
		if err := db.Update(); err != nil {
			log.Printf("warning: price update failed: %v", err)
		}
	}
}

// StartAutoUpdate runs UpdateIfStale periodically in the background.
func (db *DB) StartAutoUpdate() {
	go func() {
		for range time.Tick(time.Hour) {
			db.UpdateIfStale()
		}
	}()
}

// backfiller is the subset of storage.Store needed for cost backfill.
type backfiller interface {
	ListWithNullCosts(f storage.ListFilter) ([]storage.Record, error)
	UpdateCost(id int64, cost float64) error
}

// BackfillCosts recalculates and saves total_cost for all records that have
// NULL/empty cost. It batches updates in groups of 500 to avoid long
// transactions on large datasets. Returns the number of records updated.
func (db *DB) BackfillCosts(store backfiller) (int, error) {
	if store == nil {
		return 0, nil
	}

	batchSize := 500
	updated := 0

	for {
		records, err := store.ListWithNullCosts(storage.ListFilter{})
		if err != nil {
			return updated, fmt.Errorf("backfill query: %w", err)
		}
		if len(records) == 0 {
			break
		}

		if len(records) > batchSize {
			records = records[:batchSize]
		}

		var updateIDs []int64
		var updateCosts []float64

		for _, rec := range records {
			cost := db.Cost(rec.Provider, rec.Model, &wire.Result{
				InputTokens:       rec.InputTokens,
				OutputTokens:      rec.OutputTokens,
				CacheReadTokens:   rec.CacheReadTokens,
				CacheWriteTokens:  rec.CacheWriteTokens,
				AudioInputTokens:  0,
				AudioOutputTokens: 0,
				WebSearchRequests: 0,
			}, 1.0, false)
			if cost != nil {
				updateIDs = append(updateIDs, rec.ID)
				updateCosts = append(updateCosts, *cost)
			}
		}

		for i := range updateIDs {
			if err := store.UpdateCost(updateIDs[i], updateCosts[i]); err != nil {
				log.Printf("warning: backfill update cost for record %d: %v", updateIDs[i], err)
			} else {
				updated++
			}
		}

		if len(records) < batchSize {
			break
		}
	}

	if updated > 0 {
		log.Printf("backfill: updated %d records with new pricing data", updated)
	}
	return updated, nil
}

func (db *DB) loadCache() {
	cachePath := filepath.Join(db.dir, cacheFile)
	data, err := os.ReadFile(cachePath)
	if err != nil {
		return
	}
	if err := db.parse(data); err != nil {
		log.Printf("warning: corrupt price cache, will re-fetch: %v", err)
	}
}

func (db *DB) parse(data []byte) error {
	// genai-prices format: array of providers, each with models array
	// prices can be a number or {"base": N, "tiers": [...]}
	var providers []json.RawMessage
	if err := json.Unmarshal(data, &providers); err != nil {
		return fmt.Errorf("parse prices: %w", err)
	}

	db.mu.Lock()
	defer db.mu.Unlock()

	db.prices = make(map[string]*Price)

	for _, raw := range providers {
		var prov struct {
			Models []struct {
				ID     string `json:"id"`
				Prices struct {
					InputMTok       json.RawMessage `json:"input_mtok"`
					OutputMTok      json.RawMessage `json:"output_mtok"`
					CacheReadMTok   json.RawMessage `json:"cache_read_mtok"`
					CacheWriteMTok  json.RawMessage `json:"cache_write_mtok"`
					InputAudioMTok  json.RawMessage `json:"input_audio_mtok"`
					OutputAudioMTok json.RawMessage `json:"output_audio_mtok"`
				} `json:"prices"`
			} `json:"models"`
		}
		if json.Unmarshal(raw, &prov) != nil {
			continue
		}

		for _, m := range prov.Models {
			input := extractPrice(m.Prices.InputMTok)
			output := extractPrice(m.Prices.OutputMTok)
			if input == 0 && output == 0 {
				continue
			}
			db.prices[m.ID] = &Price{
				InputPerMTok:       input,
				OutputPerMTok:      output,
				CacheReadPerMTok:   extractPrice(m.Prices.CacheReadMTok),
				CacheWritePerMTok:  extractPrice(m.Prices.CacheWriteMTok),
				AudioInputPerMTok:  extractPrice(m.Prices.InputAudioMTok),
				AudioOutputPerMTok: extractPrice(m.Prices.OutputAudioMTok),
			}
		}
	}

	// Always merge in patch-file model prices (won't overwrite existing entries).
	patches, err := db.loadPatch()
	if err != nil {
		log.Printf("warning: failed to load price patch: %v", err)
	} else if patches != nil {
		for id, p := range patches {
			if _, exists := db.prices[id]; !exists {
				db.prices[id] = p
			}
		}
	}

	return nil
}

// extractPrice handles both plain numbers and {"base": N, "tiers": [...]} objects.
func extractPrice(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	// Try plain number first
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	// Try tiered pricing — use base price
	var tiered struct {
		Base float64 `json:"base"`
	}
	if json.Unmarshal(raw, &tiered) == nil {
		return tiered.Base
	}
	return 0
}

// marshal serializes db.prices back to the upstream genai-prices JSON format.
func (db *DB) marshal() ([]byte, error) {
	db.mu.RLock()
	defer db.mu.RUnlock()

	// Group models by the "vendor/" prefix of their keys to produce a provider
	// array similar to the upstream format.
	groups := make(map[string][]string)
	for id := range db.prices {
		vendor := "local"
		if i := strings.LastIndex(id, "/"); i >= 0 {
			vendor = id[:i]
		}
		groups[vendor] = append(groups[vendor], id)
	}

	var providers []providerJSON
	for vendor, ids := range groups {
		var models []modelJSON
		for _, id := range ids {
			p := db.prices[id]
			models = append(models, modelJSON{
				ID: id,
				Prices: struct {
					InputMTok       interface{} `json:"input_mtok"`
					OutputMTok      interface{} `json:"output_mtok"`
					CacheReadMTok   interface{} `json:"cache_read_mtok"`
					CacheWriteMTok  interface{} `json:"cache_write_mtok"`
					InputAudioMTok  interface{} `json:"-"`
					OutputAudioMTok interface{} `json:"-"`
				}{
					InputMTok:      p.InputPerMTok,
					OutputMTok:     p.OutputPerMTok,
					CacheReadMTok:  p.CacheReadPerMTok,
					CacheWriteMTok: p.CacheWritePerMTok,
				},
			})
		}
		providers = append(providers, providerJSON{ID: vendor, Models: models})
	}

	return json.Marshal(providers)
}
