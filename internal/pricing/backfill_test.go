package pricing

import (
	"math"
	"sync"
	"testing"

	"github.com/lanesket/llm.log/internal/storage"
)

// mockBackfiller tracks records with null costs and stores updated costs.
type mockBackfiller struct {
	mu      sync.Mutex
	records []storage.Record
	updated map[int64]float64 // id → cost
}

func (m *mockBackfiller) ListWithNullCosts(_ storage.ListFilter) ([]storage.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var result []storage.Record
	for _, r := range m.records {
		if r.TotalCost == nil {
			result = append(result, r)
		}
	}
	return result, nil
}

func (m *mockBackfiller) UpdateCost(id int64, cost float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updated[id] = cost
	for i := range m.records {
		if m.records[i].ID == id {
			c := cost
			m.records[i].TotalCost = &c
		}
	}
	return nil
}

func newMockBackfiller() *mockBackfiller {
	return &mockBackfiller{updated: make(map[int64]float64)}
}

func TestBackfillCosts_Basic(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4":    {InputPerMTok: 30, OutputPerMTok: 60},
		"claude-3": {InputPerMTok: 3, OutputPerMTok: 15},
	}}

	bf := newMockBackfiller()
	bf.records = []storage.Record{
		{ID: 1, Provider: "openai", Model: "gpt-4", InputTokens: 1000, OutputTokens: 500, TotalCost: nil},
		{ID: 2, Provider: "openai", Model: "gpt-4", InputTokens: 2000, OutputTokens: 1000, TotalCost: nil},
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 2 {
		t.Errorf("updated %d records, want 2", updated)
	}

	// gpt-4: 1000*30/1M + 500*60/1M = 0.03 + 0.03 = 0.06
	want1 := 1000.0*30/1e6 + 500.0*60/1e6
	bf.mu.Lock()
	cost1 := bf.updated[1]
	cost2 := bf.updated[2]
	bf.mu.Unlock()

	if cost1 != want1 {
		t.Errorf("record 1 cost = %f, want %f", cost1, want1)
	}

	// gpt-4: 2000*30/1M + 1000*60/1M = 0.06 + 0.06 = 0.12
	want2 := 2000.0*30/1e6 + 1000.0*60/1e6
	if cost2 != want2 {
		t.Errorf("record 2 cost = %f, want %f", cost2, want2)
	}
}

func TestBackfillCosts_NoNullCosts(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4": {InputPerMTok: 30, OutputPerMTok: 60},
	}}

	bf := newMockBackfiller()
	bf.records = []storage.Record{
		{ID: 1, Provider: "openai", Model: "gpt-4", InputTokens: 1000, OutputTokens: 500, TotalCost: ptr(0.06)},
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 0 {
		t.Errorf("updated %d records, want 0", updated)
	}
}

func TestBackfillCosts_UnknownModel(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4": {InputPerMTok: 30, OutputPerMTok: 60},
	}}

	bf := newMockBackfiller()
	bf.records = []storage.Record{
		{ID: 1, Provider: "openai", Model: "unknown-model", InputTokens: 1000, OutputTokens: 500, TotalCost: nil},
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 0 {
		t.Errorf("updated %d records, want 0 (unknown model)", updated)
	}
}

func TestBackfillCosts_NilStore(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4": {InputPerMTok: 30, OutputPerMTok: 60},
	}}

	updated, err := db.BackfillCosts(nil)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 0 {
		t.Errorf("updated %d records with nil store, want 0", updated)
	}
}

func TestBackfillCosts_WithCache(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"claude-sonnet-4-6": {InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.3, CacheWritePerMTok: 3.75},
	}}

	bf := newMockBackfiller()
	// input_tokens=1280 includes cache_read=1000, cache_write=200
	// uncached = 1280 - 1000 - 200 = 80
	bf.records = []storage.Record{
		{ID: 1, Provider: "anthropic", Model: "claude-sonnet-4-6",
			InputTokens: 1280, OutputTokens: 500, CacheReadTokens: 1000, CacheWriteTokens: 200, TotalCost: nil},
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 1 {
		t.Errorf("updated %d records, want 1", updated)
	}

	// uncached: 80*3/1M = 0.00024
	// output: 500*15/1M = 0.0075
	// cache read: 1000*0.3/1M = 0.0003
	// cache write: 200*3.75/1M = 0.00075
	want := 0.00024 + 0.0075 + 0.0003 + 0.00075

	bf.mu.Lock()
	cost := bf.updated[1]
	bf.mu.Unlock()

	if math.Abs(cost-want) > 0.000001 {
		t.Errorf("cost = %f, want %f", cost, want)
	}
}

func TestBackfillCosts_MixedKnownUnknown(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4": {InputPerMTok: 30, OutputPerMTok: 60},
	}}

	bf := newMockBackfiller()
	bf.records = []storage.Record{
		{ID: 1, Provider: "openai", Model: "gpt-4", InputTokens: 1000, OutputTokens: 500, TotalCost: nil},
		{ID: 2, Provider: "openai", Model: "unknown", InputTokens: 500, OutputTokens: 100, TotalCost: nil},
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 1 {
		t.Errorf("updated %d records, want 1 (only known model)", updated)
	}
}

func TestBackfillCosts_Pagination(t *testing.T) {
	db := &DB{prices: map[string]*Price{
		"gpt-4": {InputPerMTok: 30, OutputPerMTok: 60},
	}}

	bf := &mockBackfiller{
		updated: make(map[int64]float64),
	}
	// 750 records (more than batch size of 500)
	for i := int64(1); i <= 750; i++ {
		bf.records = append(bf.records, storage.Record{
			ID:           i,
			Provider:     "openai",
			Model:        "gpt-4",
			InputTokens:  1000,
			OutputTokens: 500,
			TotalCost:    nil,
		})
	}

	updated, err := db.BackfillCosts(bf)
	if err != nil {
		t.Fatalf("backfill error: %v", err)
	}
	if updated != 750 {
		t.Errorf("updated %d records, want 750", updated)
	}
}

func ptr(f float64) *float64 {
	return &f
}
