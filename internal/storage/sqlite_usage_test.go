package storage

import (
	"testing"
	"time"
)

func saveZeroUsage(t *testing.T, store *SQLite, respBody []byte, statusCode int) int64 {
	t.Helper()
	rec := &Record{
		Timestamp:    time.Now().UTC(),
		Provider:     "openai",
		Model:        "gpt-6-luna",
		Endpoint:     "/v1/responses",
		StatusCode:   statusCode,
		ResponseBody: respBody,
	}
	if err := store.Save(rec); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if rec.ID == 0 {
		t.Fatal("Save did not set record ID")
	}
	return rec.ID
}

func TestListUnparsed_FiltersAndDecompresses(t *testing.T) {
	store := testDB(t)
	body := []byte("event: response.completed\ndata: {\"usage\":{}}\n\n")
	id := saveZeroUsage(t, store, body, 200)

	// Not candidates: has tokens, error status, no body.
	withTokens := &Record{
		Timestamp: time.Now().UTC(), Provider: "openai", Model: "m", Endpoint: "/v1/responses",
		InputTokens: 5, StatusCode: 200,
	}
	if err := store.Save(withTokens); err != nil {
		t.Fatal(err)
	}
	saveZeroUsage(t, store, body, 400)

	got, err := store.ListUnparsed(0, 10)
	if err != nil {
		t.Fatalf("ListUnparsed: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d records, want 1", len(got))
	}
	if got[0].ID != id {
		t.Errorf("id = %d, want %d", got[0].ID, id)
	}
	if string(got[0].ResponseBody) != string(body) {
		t.Errorf("body = %q, want decompressed SSE", got[0].ResponseBody)
	}

	// Cursor must walk past already-seen rows.
	got, err = store.ListUnparsed(id, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("got %d records after cursor, want 0", len(got))
	}
}

func TestUpdateUsage(t *testing.T) {
	store := testDB(t)
	cost := 0.0082
	id := saveZeroUsage(t, store, []byte("data: {}"), 200)

	err := store.UpdateUsage(id, UsageUpdate{
		InputTokens: 80807, OutputTokens: 1184, CacheReadTokens: 4096,
		Streaming: true, TotalCost: &cost,
	})
	if err != nil {
		t.Fatalf("UpdateUsage: %v", err)
	}

	got, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.InputTokens != 80807 || got.OutputTokens != 1184 {
		t.Errorf("tokens = %d/%d, want 80807/1184", got.InputTokens, got.OutputTokens)
	}
	if got.CacheReadTokens != 4096 {
		t.Errorf("cache_read = %d, want 4096", got.CacheReadTokens)
	}
	if !got.Streaming {
		t.Error("streaming = false, want true")
	}
	if got.TotalCost == nil || *got.TotalCost != cost {
		t.Errorf("cost = %v, want %v", got.TotalCost, cost)
	}

	// Nil cost must leave the stored value untouched.
	err = store.UpdateUsage(id, UsageUpdate{InputTokens: 10, OutputTokens: 2})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = store.Get(id)
	if got.TotalCost == nil || *got.TotalCost != cost {
		t.Errorf("cost = %v, want unchanged %v", got.TotalCost, cost)
	}
}
