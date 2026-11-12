package pricing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPatch_FileNotFound(t *testing.T) {
	db := &DB{dir: t.TempDir()}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if patches != nil {
		t.Fatalf("expected nil patches for missing file, got %d entries", len(patches))
	}
}

func TestLoadPatch_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(patches) != 0 {
		t.Fatalf("expected 0 patches, got %d", len(patches))
	}
}

func TestLoadPatch_SingleModel(t *testing.T) {
	yaml := `models:
  my-local-model:
    input_mtok: 0.5
    output_mtok: 1.0
    cache_read_mtok: 0.1
    cache_write_mtok: 0.5
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	p, ok := patches["my-local-model"]
	if !ok {
		t.Fatal("expected my-local-model in patches")
	}
	if p.InputPerMTok != 0.5 {
		t.Errorf("input = %f, want 0.5", p.InputPerMTok)
	}
	if p.OutputPerMTok != 1.0 {
		t.Errorf("output = %f, want 1.0", p.OutputPerMTok)
	}
	if p.CacheReadPerMTok != 0.1 {
		t.Errorf("cache read = %f, want 0.1", p.CacheReadPerMTok)
	}
	if p.CacheWritePerMTok != 0.5 {
		t.Errorf("cache write = %f, want 0.5", p.CacheWritePerMTok)
	}
}

func TestLoadPatch_AllFields(t *testing.T) {
	yaml := `models:
  audio-model:
    input_mtok: 2.5
    output_mtok: 10
    cache_read_mtok: 1.25
    cache_write_mtok: 5
    input_audio_mtok: 100
    output_audio_mtok: 200
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	p, ok := patches["audio-model"]
	if !ok {
		t.Fatal("expected audio-model in patches")
	}
	if p.AudioInputPerMTok != 100 {
		t.Errorf("audio input = %f, want 100", p.AudioInputPerMTok)
	}
	if p.AudioOutputPerMTok != 200 {
		t.Errorf("audio output = %f, want 200", p.AudioOutputPerMTok)
	}
}

func TestLoadPatch_MultipleModels(t *testing.T) {
	yaml := `models:
  model-a:
    input_mtok: 0.1
    output_mtok: 0.4
  model-b:
    input_mtok: 0.5
    output_mtok: 2.0
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(patches) != 2 {
		t.Fatalf("expected 2 patches, got %d", len(patches))
	}
	if _, ok := patches["model-a"]; !ok {
		t.Error("missing model-a")
	}
	if _, ok := patches["model-b"]; !ok {
		t.Error("missing model-b")
	}
}

func TestLoadPatch_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(":::invalid yaml{{{"), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	_, err := db.loadPatch()
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
}

func TestLoadPatch_VendorPrefixedModel(t *testing.T) {
	yaml := `models:
  beamster/Qwen3.8-Flash-Next-Sushi-STQ-2.75bpw:
    input_mtok: 0.15
    output_mtok: 0.45
    cache_read_mtok: 0.016
    cache_write_mtok: 0.20
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, patchFile), []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	db := &DB{dir: dir}
	patches, err := db.loadPatch()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	p, ok := patches["beamster/Qwen3.8-Flash-Next-Sushi-STQ-2.75bpw"]
	if !ok {
		t.Fatal("expected vendor-prefixed model in patches")
	}
	if p.InputPerMTok != 0.15 {
		t.Errorf("input = %f, want 0.15", p.InputPerMTok)
	}
}
