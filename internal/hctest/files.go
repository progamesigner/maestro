package hctest

import (
	"context"
	"sync"
)

// FileCore is a fake core that also writes files, keeping them in memory.
type FileCore struct {
	*Core
	mu    sync.Mutex
	files map[string][]byte
}

func NewFileCore() *FileCore {
	return &FileCore{Core: New(), files: map[string][]byte{}}
}

func (f *FileCore) WriteFile(_ context.Context, on, path string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[on+":"+path] = append([]byte(nil), data...)
	return nil
}

// File returns what was written to path on machine on.
func (f *FileCore) File(on, path string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.files[on+":"+path]
	return b, ok
}
