package scanner

import (
	"fmt"
	"krp-content-manager/internal/hasher"
	"krp-content-manager/internal/modpack"
	"os"
	"path/filepath"
	"strings"
)

// KRP mod folder categories — all known PiBoSo subfolders
var modCategories = []string{
	"tracks",
	"karts",
	"chassis",
	"engines",
	"intakes",
	"tyres",
	"helmets",
	"templates",
}

// InstalledMod represents a mod found on the local filesystem.
type InstalledMod struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Hash       string `json:"hash"`
	Path       string `json:"path"`
	IsZip      bool   `json:"is_zip"`
	IsRawHash  bool   `json:"is_raw_hash"`          // true if encrypted .pkz (hashed as raw file)
	PackName   string `json:"pack_name,omitempty"`  // populated server-side from mod store pack groups
}

// ScanAll scans the KRP mods directory and returns all installed mods with their hashes.
func ScanAll(modsDir string) ([]InstalledMod, error) {
	var installed []InstalledMod

	for _, category := range modCategories {
		catPath := filepath.Join(modsDir, category)
		if _, err := os.Stat(catPath); os.IsNotExist(err) {
			continue
		}

		entries, err := os.ReadDir(catPath)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", catPath, err)
		}

		for _, entry := range entries {
			fullPath := filepath.Join(catPath, entry.Name())
			isZip := false
			isRaw := false

			var result hasher.HashResult

			if entry.IsDir() {
				result, err = hasher.HashPathDetailed(fullPath)
				if err != nil {
					continue // skip mods that can't be hashed
				}
			} else {
				ext := strings.ToLower(filepath.Ext(entry.Name()))
				if ext == ".pkz" || ext == ".zip" {
					isZip = true
					result, err = hasher.HashPathDetailed(fullPath)
					if err != nil {
						continue
					}
					isRaw = result.IsRaw
				} else {
					continue // skip non-mod files
				}
			}

			name := entry.Name()
			if isZip {
				name = strings.TrimSuffix(name, filepath.Ext(name))
			}

			installed = append(installed, InstalledMod{
				Name:      name,
				Type:      category,
				Hash:      result.Hash,
				Path:      fullPath,
				IsZip:     isZip,
				IsRawHash: isRaw,
			})
		}
	}

	return installed, nil
}

// CheckPack compares a mod pack against installed mods.
func CheckPack(modsDir string, pack modpack.ModPack) (modpack.PackStatus, error) {
	installed, err := ScanAll(modsDir)
	if err != nil {
		return modpack.PackStatus{}, err
	}

	// Build hash lookup
	hashMap := make(map[string]InstalledMod)
	for _, m := range installed {
		hashMap[m.Hash] = m
	}

	status := modpack.PackStatus{
		LeagueName: pack.LeagueName,
		Version:    pack.Version,
		AllGood:    true,
	}

	for _, mod := range pack.Mods {
		ms := modpack.ModStatus{
			Mod: mod,
		}

		if local, ok := hashMap[mod.Hash]; ok {
			ms.Installed = true
			ms.LocalHash = local.Hash
			ms.LocalPath = local.Path
		} else {
			status.AllGood = false
		}

		status.Mods = append(status.Mods, ms)
	}

	return status, nil
}
