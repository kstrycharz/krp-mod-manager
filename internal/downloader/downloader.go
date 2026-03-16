package downloader

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Download fetches a mod from a URL and installs it to the mods directory.
// It downloads the file, then extracts it to the appropriate subfolder.
func Download(url, modsDir, installPath string) error {
	// Create a temp file for the download
	tmpFile, err := os.CreateTemp("", "krp-mod-*.zip")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	// Download
	resp, err := http.Get(url)
	if err != nil {
		tmpFile.Close()
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		tmpFile.Close()
		return fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	if _, err := io.Copy(tmpFile, resp.Body); err != nil {
		tmpFile.Close()
		return fmt.Errorf("saving download: %w", err)
	}
	tmpFile.Close()

	// Determine target directory
	target := filepath.Join(modsDir, installPath)

	// Check if this is a .pkz file (just copy it directly)
	if strings.HasSuffix(strings.ToLower(url), ".pkz") {
		return copyFile(tmpPath, target)
	}

	// Extract zip to target
	return extractZip(tmpPath, target)
}

func extractZip(zipPath, targetDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("opening zip: %w", err)
	}
	defer r.Close()

	// Determine if there's a single top-level directory to strip
	prefix := findCommonPrefix(r.File)

	for _, f := range r.File {
		name := f.Name
		if prefix != "" {
			name = strings.TrimPrefix(name, prefix)
		}
		if name == "" {
			continue
		}

		destPath := filepath.Join(targetDir, filepath.FromSlash(name))

		// Prevent zip slip
		if !strings.HasPrefix(filepath.Clean(destPath), filepath.Clean(targetDir)) {
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(destPath, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return fmt.Errorf("creating directory: %w", err)
		}

		outFile, err := os.Create(destPath)
		if err != nil {
			return fmt.Errorf("creating file %s: %w", destPath, err)
		}

		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return fmt.Errorf("opening zip entry: %w", err)
		}

		_, err = io.Copy(outFile, rc)
		rc.Close()
		outFile.Close()
		if err != nil {
			return fmt.Errorf("extracting %s: %w", name, err)
		}
	}

	return nil
}

func findCommonPrefix(files []*zip.File) string {
	if len(files) == 0 {
		return ""
	}

	prefixes := make(map[string]bool)
	for _, f := range files {
		parts := strings.SplitN(strings.ReplaceAll(f.Name, "\\", "/"), "/", 2)
		if len(parts) >= 2 {
			prefixes[parts[0]+"/"] = true
		} else {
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

func copyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}
