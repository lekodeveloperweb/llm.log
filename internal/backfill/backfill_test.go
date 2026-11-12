package backfill

import (
	"fmt"
	"testing"

	"github.com/lanesket/llm.log/internal/storage"
)

// fakeStore is a named fake for the backfill Store interface.
type fakeStore struct {
	records []storage.Record
	updated map[int64]storage.UsageUpdate
	failOn  int64 // record id whose UpdateUsage errors
}

func (f *fakeStore) ListUnparsed(afterID int64, limit int) ([]storage.Record, error) {
	var out []storage.Record
	for _, r := range f.records {
		if r.ID > afterID {
			out = append(out, r)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (f *fakeStore) UpdateUsage(id int64, u storage.UsageUpdate) error {
	if id == f.failOn {
		return fmt.Errorf("mock update failure for %d", id)
	}
	if f.updated == nil {
		f.updated = map[int64]storage.UsageUpdate{}
	}
	f.updated[id] = u
	return nil
}

const sseResponsesBody = "event: response.created\n" +
	"data: {\"type\":\"response.created\",\"response\":{\"status\":\"in_progress\"}}\n\n" +
	"event: response.completed\n" +
	"data: {\"type\":\"response.completed\",\"response\":{\"model\":\"gpt-6-luna\"," +
	"\"usage\":{\"input_tokens\":80807,\"output_tokens\":1184," +
	"\"input_token_details\":{\"cached_tokens\":4096}}}}\n\n"

func TestRun_RecoversSSEUsage(t *testing.T) {
	fs := &fakeStore{records: []storage.Record{
		{ID: 1, Provider: "openai", Model: "gpt-6-luna", Endpoint: "/v1/responses",
			StatusCode: 200, ResponseBody: []byte(sseResponsesBody)},
	}}

	fixed, err := Run(fs, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if fixed != 1 {
		t.Fatalf("fixed = %d, want 1", fixed)
	}
	u := fs.updated[1]
	if u.InputTokens != 80807 || u.OutputTokens != 1184 {
		t.Errorf("tokens = %d/%d, want 80807/1184", u.InputTokens, u.OutputTokens)
	}
	if u.CacheReadTokens != 4096 {
		t.Errorf("cache_read = %d, want 4096", u.CacheReadTokens)
	}
	if !u.Streaming {
		t.Error("Streaming = false, want true for SSE body")
	}
}

func TestRun_SkipsUnfixableAndKeepsGoing(t *testing.T) {
	fs := &fakeStore{records: []storage.Record{
		{ID: 1, Provider: "nope", Endpoint: "/v1/responses", StatusCode: 200,
			ResponseBody: []byte("event: x\ndata: {}\n\n")},
		{ID: 2, Provider: "openai", Endpoint: "/v1/responses", StatusCode: 200,
			ResponseBody: []byte(`{"model":"gpt-4.1","usage":{"input_tokens":7,"output_tokens":3}}`)},
	}}

	fixed, err := Run(fs, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if fixed != 1 {
		t.Fatalf("fixed = %d, want 1", fixed)
	}
	if _, ok := fs.updated[1]; ok {
		t.Error("unknown-provider record must not be updated")
	}
	u := fs.updated[2]
	if u.InputTokens != 7 || u.OutputTokens != 3 {
		t.Errorf("tokens = %d/%d, want 7/3", u.InputTokens, u.OutputTokens)
	}
	if u.Streaming {
		t.Error("Streaming = true, want false for JSON body")
	}
}

func TestRun_UpdateErrorDoesNotAbort(t *testing.T) {
	fs := &fakeStore{
		failOn: 1,
		records: []storage.Record{
			{ID: 1, Provider: "openai", Endpoint: "/v1/responses", StatusCode: 200,
				ResponseBody: []byte(sseResponsesBody)},
			{ID: 2, Provider: "openai", Endpoint: "/v1/responses", StatusCode: 200,
				ResponseBody: []byte(sseResponsesBody)},
		},
	}

	fixed, err := Run(fs, nil)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if fixed != 1 {
		t.Errorf("fixed = %d, want 1", fixed)
	}
	if _, ok := fs.updated[2]; !ok {
		t.Error("record 2 must still be fixed after record 1 failed")
	}
}

func TestRun_NilStore(t *testing.T) {
	fixed, err := Run(nil, nil)
	if err != nil || fixed != 0 {
		t.Errorf("Run(nil) = %d, %v; want 0, nil", fixed, err)
	}
}
