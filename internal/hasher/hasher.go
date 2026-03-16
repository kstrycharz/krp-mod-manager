package hasher

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ContentHash produces a deterministic SHA-256 hash of a mod's contents.
//
// For directories and standard .zip files, it hashes sorted file contents so
// that a .zip and its extracted folder produce the same hash.
//
// For .pkz files (PiBoSo encrypted/packed format) that aren't valid zips,
// it hashes the raw file bytes. Two copies of the same .pkz will match,
// but a .pkz won't match its extracted folder (since we can't read inside it).

type fileEntry struct {
	RelPath string
	Open    func() (io.ReadCloser, error)
}

// HashResult includes the hash and whether it was computed from raw bytes.
type HashResult struct {
	Hash  string
	IsRaw bool // true if hashed as opaque file (encrypted .pkz)
}

func HashPath(path string) (string, error) {
	result, err := HashPathDetailed(path)
	if err != nil {
		return "", err
	}
	return result.Hash, nil
}

func HashPathDetailed(path string) (HashResult, error) {
	info, err := os.Stat(path)
	if err != nil {
		return HashResult{}, fmt.Errorf("stat %s: %w", path, err)
	}

	if info.IsDir() {
		h, err := hashDirectory(path)
		return HashResult{Hash: h, IsRaw: false}, err
	}

	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".zip" || ext == ".pkz" {
		// Try to open as zip first
		h, err := hashZip(path)
		if err == nil {
			return HashResult{Hash: h, IsRaw: false}, nil
		}
		// Not a valid zip — hash as raw file (encrypted .pkz)
		h, err = hashRawFile(path)
		return HashResult{Hash: h, IsRaw: true}, err
	}

	// .7z and any other opaque archive formats: hash raw bytes.
	// We cannot inspect their contents without an external library, so we
	// treat them the same as an encrypted .pkz — deterministic raw SHA-256.
	h, err := hashRawFile(path)
	return HashResult{Hash: h, IsRaw: true}, err
}

func hashDirectory(dir string) (string, error) {
	var entries []fileEntry

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		normalized := normalizePath(rel)
		p := path // capture for closure
		entries = append(entries, fileEntry{
			RelPath: normalized,
			Open: func() (io.ReadCloser, error) {
				return os.Open(p)
			},
		})
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("walking directory %s: %w", dir, err)
	}

	return hashEntries(entries)
}

func hashZip(path string) (string, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("opening zip %s: %w", path, err)
	}
	defer r.Close()

	// Find common prefix (top-level folder in zip) to strip it
	prefix := findCommonPrefix(r.File)

	var entries []fileEntry
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rel := f.Name
		if prefix != "" {
			rel = strings.TrimPrefix(rel, prefix)
		}
		if rel == "" {
			continue
		}
		normalized := normalizePath(rel)
		zf := f // capture for closure
		entries = append(entries, fileEntry{
			RelPath: normalized,
			Open: func() (io.ReadCloser, error) {
				return zf.Open()
			},
		})
	}

	return hashEntries(entries)
}

// findCommonPrefix finds a common top-level directory prefix in zip entries.
// Many mod zips contain a single top-level folder. We strip it so the hash
// matches the extracted folder's hash.
func findCommonPrefix(files []*zip.File) string {
	if len(files) == 0 {
		return ""
	}

	// Find first directory component of each file
	prefixes := make(map[string]bool)
	for _, f := range files {
		parts := strings.SplitN(strings.ReplaceAll(f.Name, "\\", "/"), "/", 2)
		if len(parts) >= 2 {
			prefixes[parts[0]+"/"] = true
		} else {
			// File at root level - no common prefix
			return ""
		}
	}

	if len(prefixes) == 1 {
		for p := range prefixes {
			return p
		}
	}
	return ""
}

func hashEntries(entries []fileEntry) (string, error) {
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].RelPath < entries[j].RelPath
	})

	h := sha256.New()
	for _, e := range entries {
		// Write the relative path as part of the hash
		h.Write([]byte(e.RelPath))
		h.Write([]byte{0}) // separator

		rc, err := e.Open()
		if err != nil {
			return "", fmt.Errorf("opening %s: %w", e.RelPath, err)
		}
		if _, err := io.Copy(h, rc); err != nil {
			rc.Close()
			return "", fmt.Errorf("reading %s: %w", e.RelPath, err)
		}
		rc.Close()

		h.Write([]byte{0}) // separator between files
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashRawFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("opening %s: %w", path, err)
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}

func normalizePath(p string) string {
	// Normalize to forward slashes and lowercase for consistent hashing
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.ToLower(p)
	// Remove leading slash
	p = strings.TrimPrefix(p, "/")
	return p
}
