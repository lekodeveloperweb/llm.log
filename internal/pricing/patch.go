package pricing

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const patchFile = "prices.patch.yaml"

// patchEntry is a single model's pricing from the YAML patch file.
type patchEntry struct {
	InputMTok       float64 `yaml:"input_mtok"`
	OutputMTok      float64 `yaml:"output_mtok"`
	CacheReadMTok   float64 `yaml:"cache_read_mtok"`
	CacheWriteMTok  float64 `yaml:"cache_write_mtok"`
	AudioInputMTok  float64 `yaml:"input_audio_mtok"`
	AudioOutputMTok float64 `yaml:"output_audio_mtok"`
}

// patchFile is the top-level structure of prices.patch.yaml.
type patchFileData struct {
	Models map[string]patchEntry `yaml:"models"`
}

// loadPatch reads prices.patch.yaml from the DB's data directory and returns
// the parsed model prices. Returns an empty map if the file does not exist.
func (db *DB) loadPatch() (map[string]*Price, error) {
	path := filepath.Join(db.dir, patchFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read patch file %s: %w", path, err)
	}

	var pf patchFileData
	if err := yaml.Unmarshal(data, &pf); err != nil {
		return nil, fmt.Errorf("parse patch file %s: %w", path, err)
	}

	result := make(map[string]*Price, len(pf.Models))
	for id, entry := range pf.Models {
		result[id] = &Price{
			InputPerMTok:       entry.InputMTok,
			OutputPerMTok:      entry.OutputMTok,
			CacheReadPerMTok:   entry.CacheReadMTok,
			CacheWritePerMTok:  entry.CacheWriteMTok,
			AudioInputPerMTok:  entry.AudioInputMTok,
			AudioOutputPerMTok: entry.AudioOutputMTok,
		}
	}
	return result, nil
}
