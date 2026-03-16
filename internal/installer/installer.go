package installer

import (
	"archive/zip"
	"fmt"
	"io"
	"krp-content-manager/internal/hasher"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// KnownCategories are the known KRP mod subfolder names.
var KnownCategories = []string{
	"tracks", "karts", "chassis", "engines", "intakes", "tyres", "helmets", "templates",
}

var knownCategorySet = func() map[string]bool {
	m := make(map[string]bool, len(KnownCategories))
	for _, c := range KnownCategories {
		m[c] = true
	}
	return m
}()

// CategoryDetail describes mods found in a single category within a zip.
type CategoryDetail struct {
	Category string            `json:"category"`
	ModNames []string          `json:"mod_names"`
	Hashes   map[string]string `json:"hashes,omitempty"` // modName → content hash, populated after install
}

// DetectionMethod describes how the mod category was determined.
type DetectionMethod string

const (
	DetectedByFolderStructure DetectionMethod = "folder_structure" // zip had karts/, engines/, etc. at top level
	DetectedByFileSignature   DetectionMethod = "file_signature"   // found track.ini, engine.ini, etc. inside
	DetectedByFilename        DetectionMethod = "filename"         // guessed from the filename keywords
	DetectedByFallback        DetectionMethod = "fallback"         // could not determine; used default
)

// InstallResult is the result of installing a single uploaded mod file.
type InstallResult struct {
	FileName    string           `json:"file_name"`
	ModName     string           `json:"mod_name"`
	Category    string           `json:"category"`               // primary category (or "multiple")
	Categories  []CategoryDetail `json:"categories,omitempty"`   // all categories when multi-category
	InstallPath string           `json:"install_path"`
	InstalledTo []string         `json:"installed_to,omitempty"` // all mod names across categories
	Hash        string           `json:"hash"`
	IsRaw       bool             `json:"is_raw_hash"`
	MultiMod    bool             `json:"multi_mod"`
	DetectedBy  DetectionMethod  `json:"detected_by,omitempty"`  // how category was determined
	NeedsReview bool             `json:"needs_review,omitempty"` // true when detection confidence is low
	FoundInDB   bool             `json:"found_in_db,omitempty"`  // true if hash was found in Supabase DB
	DBModName   string           `json:"db_mod_name,omitempty"`  // name from DB if found
	Error       string           `json:"error,omitempty"`
}

// InstallFile installs a mod file from tmpPath into modsDir.
//
// If the category cannot be determined with confidence (NeedsReview: true is
// returned), the file is NOT installed. The caller should present the result
// to the user, collect a confirmed category, then call InstallFileWithCategory.
func InstallFile(tmpPath, originalName, modsDir string) InstallResult {
	result := InstallResult{FileName: originalName}

	ext := strings.ToLower(filepath.Ext(originalName))
	baseName := strings.TrimSuffix(originalName, filepath.Ext(originalName))
	result.ModName = baseName

	switch ext {
	case ".zip":
		return installZip(tmpPath, originalName, baseName, modsDir, result)
	case ".pkz":
		return installPkz(tmpPath, originalName, baseName, modsDir, result)
	case ".7z":
		// .7z cannot be inspected with archive/zip. Try to detect the category
		// from the filename; if detection fails, ask the user to confirm before
		// we extract. If detection succeeds with confidence, extract immediately.
		category := detectCategoryFromName(baseName)
		if category == "" {
			// Unknown category — hold for user confirmation.
			result.DetectedBy = DetectedByFallback
			result.Category = ""
			result.NeedsReview = true
			result.Error = ".7z format: cannot inspect contents automatically — please select the mod type manually"
			if hr, err := hasher.HashPathDetailed(tmpPath); err == nil {
				result.Hash = hr.Hash
				result.IsRaw = hr.IsRaw
			}
			return result
		}
		// Category detected from filename — still ask for confirmation so the
		// user can correct it before extraction runs.
		result.DetectedBy = DetectedByFilename
		result.Category = category
		result.NeedsReview = true
		result.Error = fmt.Sprintf(".7z format: category guessed as %q from filename — please confirm", category)
		if hr, err := hasher.HashPathDetailed(tmpPath); err == nil {
			result.Hash = hr.Hash
			result.IsRaw = hr.IsRaw
		}
		return result
	default:
		result.Error = fmt.Sprintf("unsupported file type: %s (expected .zip, .pkz, or .7z)", ext)
		return result
	}
}

// InstallFileWithCategory installs a file whose category was confirmed by the user.
// Used after InstallFile returns NeedsReview: true and the user has selected
// the correct category. For .zip/.pkz this re-runs the install with the forced
// category. For .7z it copies the archive as a raw file into the chosen category
// folder (extraction must be done manually or via 7-Zip — KRP itself handles .trp).
func InstallFileWithCategory(tmpPath, originalName, modsDir, confirmedCategory string) InstallResult {
	result := InstallResult{
		FileName: originalName,
		ModName:  strings.TrimSuffix(originalName, filepath.Ext(originalName)),
		Category: confirmedCategory,
	}

	ext := strings.ToLower(filepath.Ext(originalName))
	baseName := result.ModName

	switch ext {
	case ".zip":
		r := installZip(tmpPath, originalName, baseName, modsDir, result)
		// Override whatever the installer detected with the confirmed category
		r.Category = confirmedCategory
		r.DetectedBy = DetectedByFilename // was user-confirmed
		r.NeedsReview = false
		return r
	case ".pkz":
		r := installPkz(tmpPath, originalName, baseName, modsDir, result)
		r.Category = confirmedCategory
		r.DetectedBy = DetectedByFilename
		r.NeedsReview = false
		return r
	case ".7z":
		// Extract the .7z into a staging directory, then move the resulting
		// folder(s) into modsDir/confirmedCategory/.
		// We try 7z.exe (7-Zip) first, then PowerShell Expand-Archive as a
		// fallback. If neither is available, we copy the raw archive and warn.
		destDir := filepath.Join(modsDir, confirmedCategory)
		if err := os.MkdirAll(destDir, 0755); err != nil {
			result.Error = fmt.Sprintf("creating install dir: %v", err)
			return result
		}

		extractedPath, extractErr := extract7z(tmpPath, baseName, destDir)
		if extractErr != nil {
			// Extraction failed — fall back to copying the raw archive.
			// The user will need to extract it manually.
			rawDest := filepath.Join(destDir, originalName)
			if copyErr := copyFile(tmpPath, rawDest); copyErr != nil {
				result.Error = fmt.Sprintf("extraction failed (%v); raw copy also failed: %v", extractErr, copyErr)
				return result
			}
			result.InstallPath = filepath.Join(confirmedCategory, originalName)
			result.Error = fmt.Sprintf("auto-extraction unavailable (%v) — .7z copied as-is; extract manually into %s/", extractErr, confirmedCategory)
			result.NeedsReview = false
			result.DetectedBy = DetectedByFilename
			if hr, err := hasher.HashPathDetailed(rawDest); err == nil {
				result.Hash = hr.Hash
				result.IsRaw = hr.IsRaw
			}
			return result
		}

		result.InstallPath = filepath.Join(confirmedCategory, filepath.Base(extractedPath))
		result.ModName = filepath.Base(extractedPath)
		result.DetectedBy = DetectedByFilename
		result.NeedsReview = false

		if hr, err := hasher.HashPathDetailed(extractedPath); err == nil {
			result.Hash = hr.Hash
			result.IsRaw = hr.IsRaw
		}
		return result
	default:
		result.Error = fmt.Sprintf("unsupported file type: %s", ext)
		return result
	}
}

// zipLayout describes how a zip's contents should be installed.
type zipLayout int

const (
	layoutCategoryRoot    zipLayout = iota // e.g. karts/..., engines/..., tyres/...
	layoutWrappedCategory                  // e.g. ModPack/karts/..., ModPack/engines/...
	layoutSingleMod                        // e.g. MyTrack/track.ini
	layoutModsRoot                         // e.g. bodyworks.pkz — files that go at the mods/ root
)

type zipAnalysis struct {
	layout      zipLayout
	categories  []CategoryDetail // all categories found (may be >1)
	stripPrefix string
}

// fileSignatures maps file suffixes/names found inside a zip to their KRP category.
// Each entry carries a weight — higher weight = stronger signal.
// All matching signatures accumulate so we pick the most-evidenced category.
//
// Key design decisions from real-world track inspection (PittRaceKart-v0.8):
//   - Track .ini files are NOT named "track.ini" — they are named after the track
//     (e.g. PittRaceKart_v0.8.ini). We detect them via .ini content scoring below.
//   - .edf files appear in BOTH tracks (sky/environment) AND engines/tyres/karts.
//     A bare ".edf" suffix is therefore NOT included as a signature — it would
//     cause false positives. Only explicitly prefixed .edf names are scored.
//   - .map is a very high-weight track signal — no other KRP mod type uses it.
//   - .trp (PiBoSo Track Package) is the single most reliable track signal.
//   - .tcl (track camera/lighting) and .tl (timing lines) are track-only.
//   - .amb (ambient sound) appears only in tracks.
//   - .rdf (race data file) appears only in tracks.
var fileSignatures = []struct {
	suffix   string
	category string
	weight   int
}{
	// ── Tracks ───────────────────────────────────────────────────────────────
	{".trp", "tracks", 10},      // PiBoSo Track Package — definitive
	{".map", "tracks", 9},       // track geometry — no other mod type uses .map
	{".tcl", "tracks", 7},       // track camera/lighting config
	{".tl", "tracks", 6},        // timing line definition
	{".rdf", "tracks", 6},       // race data file
	{".amb", "tracks", 5},       // ambient sound — track-only
	{"track.ini", "tracks", 10}, // explicit named track.ini (older tracks)
	{"track.edf", "tracks", 8},  // explicitly named track environment
	{"track_map.png", "tracks", 4},
	{"track_map.jpg", "tracks", 4},
	{"track_map.tga", "tracks", 4},
	{"timing.ini", "tracks", 3},
	{"lights.ini", "tracks", 2},
	{"objects.lst", "tracks", 2},
	{"surfaces.ini", "tracks", 2},

	// ── Engines ──────────────────────────────────────────────────────────────
	{"engine.ini", "engines", 10},
	{"engine.edf", "engines", 8}, // explicitly named — not bare .edf
	{".pkz", "engines", 2},       // raw .pkz inside a zip is usually an engine

	// ── Tyres ────────────────────────────────────────────────────────────────
	{"tyre.ini", "tyres", 10},
	{"tyre_front.ini", "tyres", 10},
	{"tyre_rear.ini", "tyres", 10},
	{"tyre.edf", "tyres", 8},

	// ── Karts ────────────────────────────────────────────────────────────────
	{"kart.ini", "karts", 10},
	{".kp", "karts", 10}, // PiBoSo Kart Package
	{"kart.edf", "karts", 8},
	{"body.ini", "karts", 4},
	{"steer.ini", "karts", 3},

	// ── Chassis ──────────────────────────────────────────────────────────────
	{"chassis.ini", "chassis", 10},
	{"chassis.edf", "chassis", 8},
	{"suspension.ini", "chassis", 4},

	// ── Helmets ──────────────────────────────────────────────────────────────
	{"helmet.ini", "helmets", 10},
	{"helmet.edf", "helmets", 8},
	{"visor.ini", "helmets", 4},

	// ── Intakes ──────────────────────────────────────────────────────────────
	{"intake.ini", "intakes", 10},
	{"intake.edf", "intakes", 8},

	// ── Templates / liveries ─────────────────────────────────────────────────
	{"template.png", "templates", 6},
	{"template.psd", "templates", 6},
	{"template.tga", "templates", 6},
	{"livery.ini", "templates", 4},
}

func analyzeZip(r *zip.ReadCloser) zipAnalysis {
	paths := make([]string, 0, len(r.File))
	for _, f := range r.File {
		p := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		paths = append(paths, p)
	}

	// Strategy 1: top-level folders are known categories
	// e.g. karts/BirelArt/..., engines/bs_lo206.pkz, tyres/Vega VAH/...
	topDirs := map[string]bool{}
	for _, p := range paths {
		parts := strings.SplitN(p, "/", 2)
		if len(parts) >= 2 && parts[0] != "" {
			topDirs[parts[0]] = true
		}
	}

	matchedCats := []string{}
	for _, cat := range KnownCategories {
		if topDirs[cat] {
			matchedCats = append(matchedCats, cat)
		}
	}

	if len(matchedCats) > 0 {
		details := buildCategoryDetails(paths, matchedCats, "")
		return zipAnalysis{
			layout:      layoutCategoryRoot,
			categories:  details,
			stripPrefix: "",
		}
	}

	// Strategy 2: wrapper folder then categories inside
	// e.g. LO206Pack/karts/..., LO206Pack/engines/...
	prefix := findCommonZipPrefix(r.File)
	if prefix != "" {
		wrapMatchedCats := []string{}
		for _, p := range paths {
			inner := strings.TrimPrefix(p, prefix)
			parts := strings.SplitN(inner, "/", 2)
			if len(parts) >= 2 && knownCategorySet[parts[0]] {
				found := false
				for _, c := range wrapMatchedCats {
					if c == parts[0] {
						found = true
						break
					}
				}
				if !found {
					wrapMatchedCats = append(wrapMatchedCats, parts[0])
				}
			}
		}

		if len(wrapMatchedCats) > 0 {
			strippedPaths := make([]string, 0, len(paths))
			for _, p := range paths {
				strippedPaths = append(strippedPaths, strings.TrimPrefix(p, prefix))
			}
			details := buildCategoryDetails(strippedPaths, wrapMatchedCats, "")
			return zipAnalysis{
				layout:      layoutWrappedCategory,
				categories:  details,
				stripPrefix: prefix,
			}
		}
	}

	// Strategy 2.5: mods-root files — zip contains .pkz files (e.g. bodyworks.pkz)
	// or a "bodyworks" folder that should be installed at the mods/ root level,
	// not inside a category subfolder.
	modsRootFiles := isModsRootContent(paths, prefix)
	if modsRootFiles {
		return zipAnalysis{
			layout:      layoutModsRoot,
			categories:  nil,
			stripPrefix: prefix,
		}
	}

	// Strategy 3: single mod zip — score all file signatures across all paths.
	// We tally a score per category and pick the highest scorer.
	// This handles zips that contain only the mod contents (no category folder),
	// which is the most common real-world layout for tracks (e.g. PittRaceKart
	// ships as TrackName_v0.8/ with .trp, .map, .ini, .edf, etc. inside).
	scores := map[string]int{}
	for _, p := range paths {
		stripped := strings.TrimPrefix(p, prefix)
		base := filepath.Base(stripped) // just the filename, no directory
		for _, sig := range fileSignatures {
			if strings.HasSuffix(stripped, sig.suffix) || strings.HasSuffix(base, sig.suffix) {
				scores[sig.category] += sig.weight
			}
		}

		// Special case: any *.ini whose content (readable from the zip) contains
		// the [info] + [race] sections is a KRP track ini regardless of its filename.
		// Real tracks name their ini after the track, not "track.ini".
		// We check this here using the zip reader passed down via closure.
		// NOTE: r is available in scope because analyzeZip receives *zip.ReadCloser.
		if strings.HasSuffix(stripped, ".ini") {
			if looksLikeTrackIni(r, p) {
				scores["tracks"] += 8
			}
		}
	}

	// Pick the category with the highest accumulated score.
	category := ""
	bestScore := 0
	for cat, score := range scores {
		if score > bestScore {
			bestScore = score
			category = cat
		}
	}

	return zipAnalysis{
		layout: layoutSingleMod,
		categories: []CategoryDetail{
			{Category: category},
		},
		stripPrefix: prefix,
	}
}

// buildCategoryDetails collects mod names per category from zip paths.
func buildCategoryDetails(paths []string, cats []string, prefix string) []CategoryDetail {
	catMods := map[string]map[string]bool{}
	for _, cat := range cats {
		catMods[cat] = map[string]bool{}
	}

	for _, p := range paths {
		p = strings.TrimPrefix(p, prefix)
		parts := strings.SplitN(p, "/", 3)
		if len(parts) >= 2 && catMods[parts[0]] != nil && parts[1] != "" {
			// Strip extension for .pkz/.zip files listed inside
			modName := parts[1]
			ext := strings.ToLower(filepath.Ext(modName))
			if ext == ".pkz" || ext == ".zip" {
				modName = strings.TrimSuffix(modName, filepath.Ext(modName))
			}
			catMods[parts[0]][modName] = true
		}
	}

	var details []CategoryDetail
	for _, cat := range KnownCategories {
		mods, ok := catMods[cat]
		if !ok || len(mods) == 0 {
			continue
		}
		names := make([]string, 0, len(mods))
		for m := range mods {
			names = append(names, m)
		}
		sort.Strings(names)
		details = append(details, CategoryDetail{
			Category: cat,
			ModNames: names,
		})
	}
	return details
}

func installZip(tmpPath, originalName, baseName, modsDir string, result InstallResult) InstallResult {
	r, err := zip.OpenReader(tmpPath)
	if err != nil {
		return installRawFile(tmpPath, originalName, baseName, modsDir, result)
	}
	defer r.Close()

	analysis := analyzeZip(r)

	switch analysis.layout {
	case layoutCategoryRoot, layoutWrappedCategory:
		result.Categories = analysis.categories
		result.DetectedBy = DetectedByFolderStructure

		// Collect all mod names across all categories
		var allMods []string
		var catNames []string
		for _, cd := range analysis.categories {
			catNames = append(catNames, cd.Category)
			allMods = append(allMods, cd.ModNames...)
		}
		result.InstalledTo = allMods
		result.MultiMod = len(allMods) > 1

		if len(catNames) == 1 {
			result.Category = catNames[0]
		} else {
			result.Category = strings.Join(catNames, ", ")
		}

		if len(allMods) == 1 && len(catNames) == 1 {
			result.ModName = allMods[0]
			result.InstallPath = filepath.Join(catNames[0], allMods[0])
		} else {
			result.InstallPath = result.Category + " (" + fmt.Sprintf("%d mods", len(allMods)) + ")"
		}

		if err := extractToDir(r, modsDir, analysis.stripPrefix); err != nil {
			result.Error = err.Error()
			return result
		}

		// Hash each extracted mod folder so Supabase sync has a valid hash.
		// Also store per-component hashes in CategoryDetail.Hashes so the server
		// can record pack groups for multi-mod installs (e.g. Briggs 206).
		for i, cd := range result.Categories {
			for _, modName := range cd.ModNames {
				modPath := filepath.Join(modsDir, cd.Category, modName)
				if hr, err := hasher.HashPathDetailed(modPath); err == nil {
					if result.Categories[i].Hashes == nil {
						result.Categories[i].Hashes = make(map[string]string)
					}
					result.Categories[i].Hashes[modName] = hr.Hash
					if result.Hash == "" {
						// Use the first successfully hashed component as the package hash.
						result.Hash = hr.Hash
						result.IsRaw = hr.IsRaw
					}
				} else {
					log.Printf("installer: could not hash %s/%s: %v", cd.Category, modName, err)
				}
			}
		}

	case layoutModsRoot:
		// Files that should be installed at the mods/ root.
		// Two sub-cases:
		//   a) bare .pkz file (e.g. bodyworks.pkz) → extract to modsDir root
		//   b) bodyworks/ folder → extract to modsDir root (lands in modsDir/bodyworks/)
		result.DetectedBy = DetectedByFolderStructure
		result.Category = "bodyworks" // display category
		result.ModName = baseName

		if err := extractToDir(r, modsDir, analysis.stripPrefix); err != nil {
			result.Error = err.Error()
			return result
		}

		// Collect top-level installed names for display and hash selection.
		var rootItems []string
		for _, f := range r.File {
			name := strings.ReplaceAll(f.Name, "\\", "/")
			if analysis.stripPrefix != "" {
				name = strings.TrimPrefix(name, analysis.stripPrefix)
			}
			if name == "" {
				continue
			}
			// Only record top-level entries (no slash in remaining path).
			topPart := strings.SplitN(name, "/", 2)[0]
			if topPart != "" {
				found := false
				for _, existing := range rootItems {
					if existing == topPart {
						found = true
						break
					}
				}
				if !found {
					rootItems = append(rootItems, topPart)
				}
			}
		}

		result.InstallPath = "mods/ (root)"
		if len(rootItems) == 1 {
			result.ModName = strings.TrimSuffix(rootItems[0], filepath.Ext(rootItems[0]))
			result.InstallPath = rootItems[0]
		}

		// Hash the installed item. Prefer the extracted path; fall back to the
		// zip itself so we always have a 64-char hash for DB sync.
		hashed := false
		if len(rootItems) == 1 {
			installedPath := filepath.Join(modsDir, rootItems[0])
			if hr, err := hasher.HashPathDetailed(installedPath); err == nil {
				result.Hash = hr.Hash
				result.IsRaw = hr.IsRaw
				hashed = true
			}
		}
		if !hashed {
			if hr, err := hasher.HashPathDetailed(tmpPath); err == nil {
				result.Hash = hr.Hash
				result.IsRaw = hr.IsRaw
			}
		}

	case layoutSingleMod:
		category := ""
		if len(analysis.categories) > 0 {
			category = analysis.categories[0].Category
		}

		if category != "" {
			// Confident: file signatures (including .ini content scan) pointed
			// to a specific category — proceed with install immediately.
			result.DetectedBy = DetectedByFileSignature
		} else {
			// No signatures matched — try filename keywords.
			category = detectCategoryFromName(baseName)
			if category != "" {
				result.DetectedBy = DetectedByFilename
			} else {
				result.DetectedBy = DetectedByFallback
			}
			// Either way, we are not confident — flag for user review and
			// return WITHOUT installing. The caller must call
			// InstallFileWithCategory once the user confirms.
			result.Category = category // may be "" if completely unknown
			result.NeedsReview = true
			if category == "" {
				result.Error = "cannot auto-detect mod type — please select the type manually"
			} else {
				result.Error = fmt.Sprintf("mod type guessed as %q from filename — please confirm", category)
			}
			// Hash the temp file so the record is available before install
			if hr, err := hasher.HashPathDetailed(tmpPath); err == nil {
				result.Hash = hr.Hash
				result.IsRaw = hr.IsRaw
			}
			return result
		}
		result.Category = category

		destDir := filepath.Join(modsDir, category, baseName)
		if err := os.MkdirAll(destDir, 0755); err != nil {
			result.Error = fmt.Sprintf("creating install dir: %v", err)
			return result
		}
		if err := extractToDir(r, destDir, analysis.stripPrefix); err != nil {
			result.Error = err.Error()
			return result
		}
		result.InstallPath = filepath.Join(category, baseName)

		if hr, err := hasher.HashPathDetailed(destDir); err == nil {
			result.Hash = hr.Hash
			result.IsRaw = hr.IsRaw
		}
	}

	return result
}

// extractToDir extracts a zip into destDir, stripping stripPrefix from each entry.
func extractToDir(r *zip.ReadCloser, destDir, stripPrefix string) error {
	for _, f := range r.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if stripPrefix != "" {
			name = strings.TrimPrefix(name, stripPrefix)
		}
		if name == "" || name == "/" {
			continue
		}

		destPath := filepath.Join(destDir, filepath.FromSlash(name))
		// Zip slip guard
		if !strings.HasPrefix(filepath.Clean(destPath)+string(filepath.Separator), filepath.Clean(destDir)+string(filepath.Separator)) {
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(destPath, 0755)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return fmt.Errorf("creating dir for %s: %w", name, err)
		}

		out, err := os.Create(destPath)
		if err != nil {
			return fmt.Errorf("creating %s: %w", name, err)
		}
		rc, err := f.Open()
		if err != nil {
			out.Close()
			return fmt.Errorf("opening zip entry %s: %w", name, err)
		}
		_, err = io.Copy(out, rc)
		rc.Close()
		out.Close()
		if err != nil {
			return fmt.Errorf("extracting %s: %w", name, err)
		}
	}
	return nil
}

func installPkz(tmpPath, originalName, baseName, modsDir string, result InstallResult) InstallResult {
	r, err := zip.OpenReader(tmpPath)
	if err == nil {
		r.Close()
		return installZip(tmpPath, strings.TrimSuffix(originalName, ".pkz")+".zip", baseName, modsDir, result)
	}
	return installRawFile(tmpPath, originalName, baseName, modsDir, result)
}

func installRawFile(tmpPath, originalName, baseName, modsDir string, result InstallResult) InstallResult {
	category := detectCategoryFromName(baseName)
	if category != "" {
		result.DetectedBy = DetectedByFilename
		result.NeedsReview = true // name-based detection is never 100% certain
	} else {
		// Encrypted .pkz with no recognisable name — default to karts since
		// chassis/engine .pkz files usually have recognisable names
		category = "karts"
		result.DetectedBy = DetectedByFallback
		result.NeedsReview = true
		if result.Error == "" {
			result.Error = "encrypted .pkz: could not determine type from filename; installed to karts/ — verify and move if incorrect"
		}
	}
	result.Category = category

	destPath := filepath.Join(modsDir, category, originalName)
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		result.Error = fmt.Sprintf("creating dir: %v", err)
		return result
	}

	in, err := os.Open(tmpPath)
	if err != nil {
		result.Error = fmt.Sprintf("reading upload: %v", err)
		return result
	}
	defer in.Close()

	out, err := os.Create(destPath)
	if err != nil {
		result.Error = fmt.Sprintf("creating destination: %v", err)
		return result
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		result.Error = fmt.Sprintf("copying file: %v", err)
		return result
	}

	result.InstallPath = filepath.Join(category, originalName)

	if hr, err := hasher.HashPathDetailed(destPath); err == nil {
		result.Hash = hr.Hash
		result.IsRaw = hr.IsRaw
	}

	return result
}

// looksLikeTrackIni reads a zip entry and checks whether its content looks like
// a KRP track configuration file. Real KRP tracks name their .ini after the
// track (e.g. PittRaceKart_v0.8.ini) rather than "track.ini", so we cannot
// rely on the filename alone.
//
// A KRP track .ini contains an [info] section with name= and length= keys,
// and typically a [race] section. We read only the first 512 bytes to keep
// this fast — the [info] header is always near the top.
func looksLikeTrackIni(r *zip.ReadCloser, zipPath string) bool {
	for _, f := range r.File {
		p := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if p != zipPath {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return false
		}
		buf := make([]byte, 512)
		n, _ := rc.Read(buf)
		rc.Close()
		content := strings.ToLower(string(buf[:n]))
		// Must have [info] section; strong indicator if it also has length= or [race]
		if strings.Contains(content, "[info]") {
			if strings.Contains(content, "length=") || strings.Contains(content, "[race]") {
				return true
			}
		}
		return false
	}
	return false
}

func findCommonZipPrefix(files []*zip.File) string {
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

// isModsRootContent checks if a zip's contents should be installed directly at
// the mods/ root level rather than inside a category subfolder. This handles
// zips that contain bodyworks.pkz, bodyworks/ folders, or similar mods-root
// content that KRP expects at the top of the mods directory.
func isModsRootContent(paths []string, prefix string) bool {
	// Known mods-root files and directories. These go directly in the mods/
	// folder, not inside tracks/, karts/, etc.
	modsRootNames := map[string]bool{
		"bodyworks.pkz": true,
		"bodyworks":     true,
	}

	for _, p := range paths {
		stripped := strings.TrimPrefix(p, prefix)
		parts := strings.SplitN(stripped, "/", 2)
		if len(parts) >= 1 && parts[0] != "" {
			name := strings.ToLower(parts[0])
			if modsRootNames[name] {
				return true
			}
		}
	}
	return false
}

// extract7z extracts a .7z archive into destDir and returns the path of the
// primary extracted folder (the mod directory that should go into the category).
//
// Strategy:
//  1. Try 7z.exe (standard 7-Zip install on Windows, also on PATH in many setups).
//  2. Try the full default install paths for 7-Zip on Windows.
//  3. If nothing works, return an error so the caller can fall back to raw copy.
//
// The .7z is extracted into a temp staging folder inside destDir, then the
// resulting top-level directory is moved to its final location. This matches
// the .zip single-mod layout: mods/tracks/PittRaceKart_v0.8/ etc.
func extract7z(srcPath, baseName, destDir string) (string, error) {
	// Find the 7z executable.
	sevenZip, err := find7zExe()
	if err != nil {
		return "", fmt.Errorf("7-Zip not found: %w", err)
	}

	// Stage into a temporary directory so we can inspect what was extracted.
	stagingDir := filepath.Join(destDir, ".7z_staging_"+baseName)
	if err := os.MkdirAll(stagingDir, 0755); err != nil {
		return "", fmt.Errorf("creating staging dir: %w", err)
	}
	defer os.RemoveAll(stagingDir) // clean up staging regardless of outcome

	// Run: 7z x <srcPath> -o<stagingDir> -y
	cmd := exec.Command(sevenZip, "x", srcPath, "-o"+stagingDir, "-y")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("7z extraction failed: %v\n%s", err, string(out))
	}

	// Find what was extracted. We expect either:
	//   a) A single top-level directory  → that IS the mod folder.
	//   b) Files at the root             → we treat the whole staging dir as the mod.
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return "", fmt.Errorf("reading staging dir: %w", err)
	}

	var modSrcPath string
	if len(entries) == 1 && entries[0].IsDir() {
		// Single extracted folder — use it directly.
		modSrcPath = filepath.Join(stagingDir, entries[0].Name())
	} else if len(entries) > 0 {
		// Multiple items or loose files — wrap them into a named folder.
		// Create modsDir/<category>/<baseName>/ and copy everything there.
		wrapDir := filepath.Join(destDir, baseName)
		if err := os.MkdirAll(wrapDir, 0755); err != nil {
			return "", fmt.Errorf("creating wrap dir: %w", err)
		}
		if err := copyDirContents(stagingDir, wrapDir); err != nil {
			return "", fmt.Errorf("moving extracted files: %w", err)
		}
		return wrapDir, nil
	} else {
		return "", fmt.Errorf("7z extracted nothing")
	}

	// Move the single extracted folder to its final location.
	finalName := filepath.Base(modSrcPath) // e.g. "PittRaceKart_v0.8"
	finalPath := filepath.Join(destDir, finalName)

	// If destination already exists, remove it so we can do a clean move.
	os.RemoveAll(finalPath)
	if err := os.Rename(modSrcPath, finalPath); err != nil {
		// Rename can fail across drives — fall back to copy+remove.
		if err2 := copyDirContents(modSrcPath, finalPath); err2 != nil {
			return "", fmt.Errorf("moving extracted folder: %w", err2)
		}
	}
	return finalPath, nil
}

// find7zExe locates the 7z executable.
// Tries PATH first, then common Windows install locations.
func find7zExe() (string, error) {
	// Try PATH first (works on any OS if 7z is installed globally).
	if path, err := exec.LookPath("7z"); err == nil {
		return path, nil
	}
	// Common Windows installation paths for 7-Zip.
	candidates := []string{
		`C:\Program Files\7-Zip\7z.exe`,
		`C:\Program Files (x86)\7-Zip\7z.exe`,
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", fmt.Errorf("not found in PATH or default install locations")
}

// copyDirContents recursively copies all contents of src into dst.
func copyDirContents(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		return copyFile(path, target)
	})
}

// copyFile copies a single file from src to dst, creating parent dirs as needed.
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

// detectCategoryFromName guesses the KRP mod category from the filename.
// Keywords are checked in priority order — more specific matches first.
// Returns "" when no keyword matches (caller should treat result as uncertain).
func detectCategoryFromName(name string) string {
	lower := strings.ToLower(name)

	// Use ordered priority slices so more specific / less ambiguous keywords win
	// over shorter generic ones (e.g. "engine" before "eng").
	type kw struct {
		word string
		cat  string
	}

	keywords := []kw{
		// ── Engines (check before "kart" since engine names often contain brand names) ──
		{"engine", "engines"},
		{"motor", "engines"},
		// Specific engine model names used in KRP
		{"lo206", "engines"}, {"lo 206", "engines"}, {"206", "engines"},
		{"ka100", "engines"}, {"ka 100", "engines"},
		{"iame", "engines"},
		{"x30", "engines"},
		{"rotax", "engines"},
		{"leopard", "engines"},
		{"rok", "engines"},   // Vortex ROK
		{"vortex", "engines"},
		{"parilla", "engines"},
		{"tag", "engines"},   // generic TAG engine class
		{"briggs", "engines"},
		{"world formula", "engines"},
		{"clone", "engines"}, // "clone" engines
		{"honda", "engines"},
		{"yamaha", "engines"},
		{"shifter", "engines"},
		{"cr80", "engines"}, {"cr125", "engines"},
		{"kt100", "engines"},
		{"tm", "engines"}, // TM Racing engines

		// ── Tyres ──
		{"tyre", "tyres"}, {"tire", "tyres"},
		{"mojo", "tyres"},
		{"vega", "tyres"},
		{"bridgestone", "tyres"},
		{"dunlop", "tyres"},
		{"lecont", "tyres"},
		{"maxxis", "tyres"},
		{"mg", "tyres"}, // MG tyres
		{"hoosier", "tyres"},
		{"douglas", "tyres"},
		{"american racer", "tyres"},

		// ── Chassis ──
		{"chassis", "chassis"},
		{"frame", "chassis"},

		// ── Tracks ──
		{"track", "tracks"},
		{"circuit", "tracks"},
		{"karting", "tracks"},
		{"raceway", "tracks"},
		{"speedway", "tracks"},
		{"kart park", "tracks"},
		{"kartpark", "tracks"},
		{"arena", "tracks"},
		{"course", "tracks"},
		{"layout", "tracks"},

		// ── Helmets ──
		{"helmet", "helmets"},
		{"lid", "helmets"},

		// ── Intakes ──
		{"intake", "intakes"},
		{"airbox", "intakes"},
		{"filter", "intakes"},

		// ── Templates ──
		{"template", "templates"},
		{"livery", "templates"},
		{"skin", "templates"},
	}

	for _, k := range keywords {
		if strings.Contains(lower, k.word) {
			return k.cat
		}
	}
	return ""
}
