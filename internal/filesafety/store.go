package filesafety

import (
	"encoding/json"
	"fmt"
	"os"
)

// JSONStore persists a typed JSON ledger using atomic temp-sync-replace writes.
type JSONStore[T any] struct {
	Path string
}

// Load reads and decodes the ledger. Missing files return a zero value and nil error;
// corrupt JSON fails closed with an error rather than overwriting state.
func (s *JSONStore[T]) Load() (T, error) {
	var zero T
	if s == nil || s.Path == "" {
		return zero, fmt.Errorf("filesafety: empty JSONStore path")
	}
	data, err := os.ReadFile(s.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return zero, nil
		}
		return zero, fmt.Errorf("read %s: %w", s.Path, err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return zero, fmt.Errorf("decode %s: %w", s.Path, err)
	}
	return v, nil
}

// Save encodes v as indented JSON and writes it atomically to disk.
func (s *JSONStore[T]) Save(v T) error {
	if s == nil || s.Path == "" {
		return fmt.Errorf("filesafety: empty JSONStore path")
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", s.Path, err)
	}
	data = append(data, '\n')
	return WriteFileAtomic(s.Path, data, 0o644)
}
