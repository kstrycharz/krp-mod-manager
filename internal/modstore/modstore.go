package modstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// StoredMod represents a known mod with its metadata and download info.
type StoredMod struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`                   // category: tracks, karts, engines, etc.
	Hash        string   `json:"hash"`                   // content hash
	IsRawHash   bool     `json:"is_raw_hash,omitempty"`  // encrypted .pkz
	DownloadURL string   `json:"download_url,omitempty"` // where to get it
	InstallPath string   `json:"install_path,omitempty"` // relative path within mods dir
	SourcePack  string   `json:"source_pack,omitempty"`  // which mod pack zip this came from
	Tags        []string `json:"tags,omitempty"`          // user tags
}

// PackGroup tracks multiple mod components installed together from one source
// package (e.g. a Briggs 206 zip that installs to engines/, chassis/, tyres/).
// This allows the UI to display them as a single "pack" entry.
type PackGroup struct {
	PackName        string   `json:"pack_name"`             // display name (derived from original filename)
	SourceFile      string   `json:"source_file,omitempty"` // original uploaded filename
	ComponentHashes []string `json:"component_hashes"`      // content hashes of each installed component
}

// Store is the persistent mod database.
type Store struct {
	Mods       []StoredMod `json:"mods"`
	PackGroups []PackGroup `json:"pack_groups,omitempty"`
	mu         sync.RWMutex
	path       string
}

func storePath() string {
	exe, _ := os.Executable()
	return filepath.Join(filepath.Dir(exe), "krp-cm-modstore.json")
}

// Load reads the mod store from disk, creating an empty one if it doesn't exist.
func Load() (*Store, error) {
	s := &Store{
		path: storePath(),
	}

	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}

	if err := json.Unmarshal(data, s); err != nil {
		return nil, err
	}

	return s, nil
}

// Save writes the mod store to disk.
func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0644)
}

// Upsert adds or updates a mod in the store by hash.
// If a mod with the same hash exists, it updates the fields.
func (s *Store) Upsert(mod StoredMod) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, m := range s.Mods {
		if m.Hash == mod.Hash {
			// Merge: keep existing download_url if new one is empty
			if mod.DownloadURL == "" && m.DownloadURL != "" {
				mod.DownloadURL = m.DownloadURL
			}
			if mod.SourcePack == "" && m.SourcePack != "" {
				mod.SourcePack = m.SourcePack
			}
			s.Mods[i] = mod
			return
		}
	}

	s.Mods = append(s.Mods, mod)
}

// SetDownloadURL sets the download URL for a mod identified by hash.
func (s *Store) SetDownloadURL(hash, url string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, m := range s.Mods {
		if m.Hash == hash {
			s.Mods[i].DownloadURL = url
			return true
		}
	}
	return false
}

// FindByHash returns the stored mod with the given hash, if any.
func (s *Store) FindByHash(hash string) (StoredMod, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, m := range s.Mods {
		if m.Hash == hash {
			return m, true
		}
	}
	return StoredMod{}, false
}

// FindByName returns all stored mods with the given name (case-sensitive).
func (s *Store) FindByName(name string) []StoredMod {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var results []StoredMod
	for _, m := range s.Mods {
		if m.Name == name {
			results = append(results, m)
		}
	}
	return results
}

// All returns a copy of all stored mods.
func (s *Store) All() []StoredMod {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]StoredMod, len(s.Mods))
	copy(out, s.Mods)
	return out
}

// Remove deletes a mod by hash. Returns true if found and removed.
func (s *Store) Remove(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, m := range s.Mods {
		if m.Hash == hash {
			s.Mods = append(s.Mods[:i], s.Mods[i+1:]...)
			return true
		}
	}
	return false
}

// Count returns the total number of stored mods.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.Mods)
}

// PackGroupCount returns the total number of stored pack groups.
func (s *Store) PackGroupCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.PackGroups)
}

// UpsertPackGroup adds or updates a pack group, keyed by PackName.
func (s *Store) UpsertPackGroup(pg PackGroup) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.PackGroups {
		if p.PackName == pg.PackName {
			s.PackGroups[i] = pg
			return
		}
	}
	s.PackGroups = append(s.PackGroups, pg)
}

// FindPackByComponentHash returns the first PackGroup that contains the given hash.
func (s *Store) FindPackByComponentHash(hash string) (PackGroup, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, pg := range s.PackGroups {
		for _, h := range pg.ComponentHashes {
			if h == hash {
				return pg, true
			}
		}
	}
	return PackGroup{}, false
}
