package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"krp-content-manager/internal/config"
	"krp-content-manager/internal/downloader"
	"krp-content-manager/internal/hasher"
	"krp-content-manager/internal/installer"
	"krp-content-manager/internal/modpack"
	"krp-content-manager/internal/modstore"
	"krp-content-manager/internal/scanner"
	supa "krp-content-manager/internal/supabase"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type Server struct {
	cfg         *config.Config
	store       *modstore.Store
	supa        *supa.Client // nil when Supabase is not configured
	mux         *http.ServeMux
	frontend    fs.FS
	downloads   sync.Map // track active downloads
	pendingMods sync.Map // tmpPath keyed by token — mods awaiting category confirmation
}

// pendingMod holds a temp file path and partial result for a mod that needs
// user confirmation before it can be installed.
type pendingMod struct {
	TmpPath      string                `json:"tmp_path"`
	OriginalName string                `json:"original_name"`
	Result       installer.InstallResult `json:"result"`
}

type downloadStatus struct {
	ModName string `json:"mod_name"`
	Status  string `json:"status"` // "downloading", "installing", "done", "error"
	Error   string `json:"error,omitempty"`
}

func New(cfg *config.Config, store *modstore.Store, frontend fs.FS) *Server {
	supaClient := supa.NewClient(cfg.SupabaseURL, cfg.SupabaseAnonKey)
	if supaClient != nil {
		log.Printf("Supabase sync enabled (%s)", cfg.SupabaseURL)
	}
	s := &Server{
		cfg:      cfg,
		store:    store,
		supa:     supaClient,
		mux:      http.NewServeMux(),
		frontend: frontend,
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	// API routes
	s.mux.HandleFunc("/api/config", s.handleConfig)
	s.mux.HandleFunc("/api/scan", s.handleScan)
	s.mux.HandleFunc("/api/check", s.handleCheck)
	s.mux.HandleFunc("/api/hash", s.handleHash)
	s.mux.HandleFunc("/api/download", s.handleDownload)
	s.mux.HandleFunc("/api/download-status", s.handleDownloadStatus)
	s.mux.HandleFunc("/api/import-pack", s.handleImportPack)
	s.mux.HandleFunc("/api/create-pack", s.handleCreatePack)
	s.mux.HandleFunc("/api/upload-mod", s.handleUploadMod)
	s.mux.HandleFunc("/api/upload-mod/confirm", s.handleConfirmMod)
	s.mux.HandleFunc("/api/modstore", s.handleModStore)
	s.mux.HandleFunc("/api/modstore/url", s.handleModStoreSetURL)
	s.mux.HandleFunc("/api/debug/folders", s.handleDebugFolders)

	// Supabase sync endpoints
	s.mux.HandleFunc("/api/supabase/sync-mod", s.handleSupabaseSyncMod)
	s.mux.HandleFunc("/api/supabase/verify", s.handleSupabaseVerify)
	s.mux.HandleFunc("/api/supabase/league", s.handleSupabaseLeague)
	s.mux.HandleFunc("/api/supabase/league/compliance", s.handleLeagueCompliance)
	s.mux.HandleFunc("/api/supabase/platform", s.handleSupabasePlatform)
	s.mux.HandleFunc("/api/supabase/status", s.handleSupabaseStatus)
	s.mux.HandleFunc("/api/supabase/ping", s.handleSupabasePing)
	s.mux.HandleFunc("/api/supabase/report-issue", s.handleReportIssue)

	// Serve frontend
	s.mux.Handle("/", http.FileServer(http.FS(s.frontend)))
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// GET/POST /api/config - get or update configuration
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, s.cfg)
		return
	}

	if r.Method == http.MethodPost {
		var newCfg config.Config
		if err := json.NewDecoder(r.Body).Decode(&newCfg); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		s.cfg.KRPModsPath = newCfg.KRPModsPath
		if err := s.cfg.Save(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, s.cfg)
		return
	}

	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// GET /api/scan - scan installed mods
func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	mods, err := scanner.ScanAll(s.cfg.KRPModsPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Persist scanned mods to store and annotate with pack membership
	for i, m := range mods {
		s.store.Upsert(modstore.StoredMod{
			Name:        m.Name,
			Type:        m.Type,
			Hash:        m.Hash,
			IsRawHash:   m.IsRawHash,
			InstallPath: filepath.ToSlash(filepath.Join(m.Type, filepath.Base(m.Path))),
		})
		// Annotate with pack name if this mod is part of a tracked pack group
		if pg, found := s.store.FindPackByComponentHash(m.Hash); found {
			mods[i].PackName = pg.PackName
		}
	}
	if err := s.store.Save(); err != nil {
		log.Printf("Warning: could not save mod store: %v", err)
	}

	writeJSON(w, mods)
}

// POST /api/check - check a mod pack against installed mods
func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var pack modpack.ModPack
	if err := json.NewDecoder(r.Body).Decode(&pack); err != nil {
		writeError(w, http.StatusBadRequest, "invalid mod pack JSON")
		return
	}

	status, err := scanner.CheckPack(s.cfg.KRPModsPath, pack)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, status)
}

// POST /api/hash - hash a specific path (file or directory)
func (s *Server) handleHash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	hash, err := hasher.HashPath(req.Path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, map[string]string{"hash": hash, "path": req.Path})
}

// POST /api/download - download and install a mod
func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Mod modpack.Mod `json:"mod"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if req.Mod.DownloadURL == "" {
		writeError(w, http.StatusBadRequest, "no download URL provided")
		return
	}

	// Determine install path
	installPath := req.Mod.InstallPath
	if installPath == "" {
		installPath = filepath.Join(req.Mod.Type, req.Mod.Name)
	}

	// Track download status
	s.downloads.Store(req.Mod.Name, downloadStatus{
		ModName: req.Mod.Name,
		Status:  "downloading",
	})

	go func() {
		err := downloader.Download(req.Mod.DownloadURL, s.cfg.KRPModsPath, installPath)
		if err != nil {
			s.downloads.Store(req.Mod.Name, downloadStatus{
				ModName: req.Mod.Name,
				Status:  "error",
				Error:   err.Error(),
			})
			return
		}
		s.downloads.Store(req.Mod.Name, downloadStatus{
			ModName: req.Mod.Name,
			Status:  "done",
		})
	}()

	writeJSON(w, map[string]string{"status": "started", "mod": req.Mod.Name})
}

// GET /api/download-status - get status of all downloads
func (s *Server) handleDownloadStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var statuses []downloadStatus
	s.downloads.Range(func(key, value interface{}) bool {
		statuses = append(statuses, value.(downloadStatus))
		return true
	})

	writeJSON(w, statuses)
}

// POST /api/import-pack - import a mod pack from uploaded JSON file
func (s *Server) handleImportPack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read body")
		return
	}

	var pack modpack.ModPack
	if err := json.Unmarshal(body, &pack); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid mod pack JSON: %v", err))
		return
	}

	if pack.LeagueName == "" {
		writeError(w, http.StatusBadRequest, "league_name is required")
		return
	}

	// Check the pack against installed mods
	status, err := scanner.CheckPack(s.cfg.KRPModsPath, pack)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, status)
}

// POST /api/create-pack - create a mod pack JSON from installed mods
func (s *Server) handleCreatePack(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		LeagueName string   `json:"league_name"`
		Version    string   `json:"version"`
		ModPaths   []string `json:"mod_paths"` // relative paths within mods dir
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	pack := modpack.ModPack{
		LeagueName: req.LeagueName,
		Version:    req.Version,
	}

	for _, modPath := range req.ModPaths {
		fullPath := filepath.Join(s.cfg.KRPModsPath, modPath)
		hash, err := hasher.HashPath(fullPath)
		if err != nil {
			log.Printf("Warning: could not hash %s: %v", modPath, err)
			continue
		}

		parts := strings.SplitN(filepath.ToSlash(modPath), "/", 2)
		modType := "other"
		modName := modPath
		if len(parts) == 2 {
			modType = parts[0]
			modName = parts[1]
		}

		// Strip extension for pkz/zip
		ext := strings.ToLower(filepath.Ext(modName))
		if ext == ".pkz" || ext == ".zip" {
			modName = strings.TrimSuffix(modName, filepath.Ext(modName))
		}

		// Look up stored download URL
		downloadURL := ""
		if stored, ok := s.store.FindByHash(hash); ok {
			downloadURL = stored.DownloadURL
		}

		pack.Mods = append(pack.Mods, modpack.Mod{
			Name:        modName,
			Type:        modType,
			Hash:        hash,
			DownloadURL: downloadURL,
			InstallPath: modPath,
		})
	}

	writeJSON(w, pack)
}

// POST /api/upload-mod - accept multipart upload of .zip/.pkz files and install them
// Accepts multiple files in a single request (field name: "mods").
// Optionally accepts "category" field to override auto-detection.
func (s *Server) handleUploadMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// Limit upload size to 2GB total
	r.Body = http.MaxBytesReader(w, r.Body, 2<<30)
	if err := r.ParseMultipartForm(64 << 20); err != nil { // 64MB memory buffer
		writeError(w, http.StatusBadRequest, "failed to parse form: "+err.Error())
		return
	}

	overrideCategory := r.FormValue("category") // optional

	files := r.MultipartForm.File["mods"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "no files uploaded (field name must be 'mods')")
		return
	}

	var results []installer.InstallResult

	for _, fh := range files {
		// Save to temp file
		tmpFile, err := os.CreateTemp("", "krp-upload-*"+filepath.Ext(fh.Filename))
		if err != nil {
			results = append(results, installer.InstallResult{
				FileName: fh.Filename,
				Error:    "could not create temp file: " + err.Error(),
			})
			continue
		}
		tmpPath := tmpFile.Name()

		src, err := fh.Open()
		if err != nil {
			tmpFile.Close()
			os.Remove(tmpPath)
			results = append(results, installer.InstallResult{
				FileName: fh.Filename,
				Error:    "could not open upload: " + err.Error(),
			})
			continue
		}

		_, err = io.Copy(tmpFile, src)
		src.Close()
		tmpFile.Close()
		if err != nil {
			os.Remove(tmpPath)
			results = append(results, installer.InstallResult{
				FileName: fh.Filename,
				Error:    "could not save upload: " + err.Error(),
			})
			continue
		}

		// ── Supabase hash lookup ──────────────────────────────────────────
		// Before attempting local detection, hash the file and check Supabase.
		// If the hash is already in the DB we know the exact category and mod
		// name — install directly without any user confirmation step.
		if s.supa.Enabled() && overrideCategory == "" {
			if hr, hashErr := hasher.HashPathDetailed(tmpPath); hashErr == nil && len(hr.Hash) == 64 {
				if remote, lookupErr := s.supa.VerifyHash(hr.Hash); lookupErr == nil && remote.Found {
					// Map the DB component type (tracks/karts/etc.) to a KRP folder name.
					// The DB stores singular enum values ("track") but KRP folders are plural.
					dbCategory := remote.Type
					result := installer.InstallFileWithCategory(tmpPath, fh.Filename, s.cfg.KRPModsPath, dbCategory)
					result.NeedsReview = false
					result.FoundInDB = true
					result.DBModName = remote.ComponentName
					os.Remove(tmpPath)
					log.Printf("DB match: %s → %s/%s via hash lookup (remote name=%s)",
						fh.Filename, dbCategory, result.ModName, remote.ComponentName)
					results = append(results, result)
					if result.Error == "" {
						r := result
						go func() {
							if err := s.syncInstallResultToSupabase(r); err != nil {
								log.Printf("Supabase sync failed for %s: %v", r.FileName, err)
							}
						}()
					}
					continue
				}
			}
		}

		// Install (or detect-only if category is uncertain)
		result := installer.InstallFile(tmpPath, fh.Filename, s.cfg.KRPModsPath)

		// Override category if caller explicitly specified one
		if overrideCategory != "" {
			result2 := installer.InstallFileWithCategory(tmpPath, fh.Filename, s.cfg.KRPModsPath, overrideCategory)
			os.Remove(tmpPath)
			result2.NeedsReview = false
			log.Printf("Installed mod (override): %s → %s (hash: %s)", fh.Filename, result2.InstallPath, result2.Hash)
			results = append(results, result2)
			if result2.Error == "" && s.supa.Enabled() {
				r2 := result2
				go func() {
					if err := s.syncInstallResultToSupabase(r2); err != nil {
						log.Printf("Supabase sync failed for %s: %v", r2.FileName, err)
					}
				}()
			}
			continue
		}

		if result.NeedsReview {
			// Category is uncertain — keep the tmp file and issue a token so the
			// frontend can prompt the user and call /api/upload-mod/confirm.
			token := newToken()
			s.pendingMods.Store(token, pendingMod{
				TmpPath:      tmpPath,
				OriginalName: fh.Filename,
				Result:       result,
			})
			result.InstallPath = "" // not installed yet
			result.Error = ""       // clear — error field is shown as a hard failure in UI
			// Embed the token so the frontend knows to show the confirmation dialog
			// We reuse the InstallPath field with a special prefix
			result.InstallPath = "pending:" + token
			log.Printf("Mod needs review: %s (token=%s, guessed=%s, method=%s)",
				fh.Filename, token, result.Category, result.DetectedBy)
			results = append(results, result)
			continue
		}

		os.Remove(tmpPath)

		// Record pack group for multi-mod installs (e.g. Briggs 206 with engines+chassis+tyres)
		if result.MultiMod {
			s.recordPackGroup(result)
		}

		log.Printf("Installed mod: %s → %s (hash: %s)", fh.Filename, result.InstallPath, result.Hash)
		results = append(results, result)

		// Fire-and-forget: sync to Supabase if configured
		if result.Error == "" && s.supa.Enabled() {
			r := result
			go func() {
				if err := s.syncInstallResultToSupabase(r); err != nil {
					log.Printf("Supabase sync failed for %s: %v", r.FileName, err)
				}
			}()
		}
	}

	writeJSON(w, results)
}

// GET/POST /api/modstore - get all stored mods or upsert a mod
func (s *Server) handleModStore(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		writeJSON(w, s.store.All())
		return
	}

	if r.Method == http.MethodPost {
		var mod modstore.StoredMod
		if err := json.NewDecoder(r.Body).Decode(&mod); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		s.store.Upsert(mod)
		if err := s.store.Save(); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save: "+err.Error())
			return
		}
		writeJSON(w, mod)
		return
	}

	if r.Method == http.MethodDelete {
		var req struct {
			Hash string `json:"hash"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		removed := s.store.Remove(req.Hash)
		if removed {
			s.store.Save()
		}
		writeJSON(w, map[string]bool{"removed": removed})
		return
	}

	writeError(w, http.StatusMethodNotAllowed, "method not allowed")
}

// POST /api/modstore/url - set download URL for a mod by hash
func (s *Server) handleModStoreSetURL(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Hash string `json:"hash"`
		URL  string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	found := s.store.SetDownloadURL(req.Hash, req.URL)
	if !found {
		writeError(w, http.StatusNotFound, "no mod with that hash in store")
		return
	}

	if err := s.store.Save(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save: "+err.Error())
		return
	}

	writeJSON(w, map[string]interface{}{"updated": true, "hash": req.Hash})
}

func (s *Server) ListenAndServe(addr string) error {
	log.Printf("KRP Content Manager running at http://localhost%s", addr)
	return http.ListenAndServe(addr, s)
}

// recordPackGroup stores a PackGroup entry for multi-mod installs so the UI can
// display all components (e.g. engines + chassis + tyres) as a single entry.
func (s *Server) recordPackGroup(result installer.InstallResult) {
	if !result.MultiMod || len(result.Categories) == 0 || result.Error != "" {
		return
	}
	var componentHashes []string
	for _, cd := range result.Categories {
		for _, hash := range cd.Hashes {
			if hash != "" {
				componentHashes = append(componentHashes, hash)
			}
		}
	}
	if len(componentHashes) == 0 {
		return
	}
	s.store.UpsertPackGroup(modstore.PackGroup{
		PackName:        result.ModName,
		SourceFile:      result.FileName,
		ComponentHashes: componentHashes,
	})
	if err := s.store.Save(); err != nil {
		log.Printf("Warning: could not save pack group for %s: %v", result.ModName, err)
	}
	log.Printf("Recorded pack group: %s (%d components)", result.ModName, len(componentHashes))
}

// ─────────────────────────────────────────────────────────────────────────────
// GET /api/debug/folders
// Returns the mods directory structure and store statistics for debugging.
// ─────────────────────────────────────────────────────────────────────────────
func (s *Server) handleDebugFolders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	type FileEntry struct {
		Name      string `json:"name"`
		IsDir     bool   `json:"is_dir"`
		SizeBytes int64  `json:"size_bytes,omitempty"`
	}
	type FolderInfo struct {
		Name       string      `json:"name"`
		Path       string      `json:"path"`
		Exists     bool        `json:"exists"`
		EntryCount int         `json:"entry_count"`
		SizeBytes  int64       `json:"size_bytes"`
		Entries    []FileEntry `json:"entries"`
	}
	type DebugInfo struct {
		ModsPath    string       `json:"mods_path"`
		PathExists  bool         `json:"path_exists"`
		DefaultPath string       `json:"default_path"`
		Categories  []FolderInfo `json:"categories"`
		StoredMods  int          `json:"stored_mods"`
		PackGroups  int          `json:"pack_groups"`
	}

	modsPath := s.cfg.KRPModsPath
	_, statErr := os.Stat(modsPath)
	pathExists := statErr == nil

	knownCats := []string{"tracks", "karts", "chassis", "engines", "intakes", "tyres", "helmets", "templates"}
	categories := make([]FolderInfo, 0, len(knownCats))

	for _, cat := range knownCats {
		catPath := filepath.Join(modsPath, cat)
		info := FolderInfo{
			Name:    cat,
			Path:    catPath,
			Exists:  false,
			Entries: []FileEntry{},
		}
		if entries, err := os.ReadDir(catPath); err == nil {
			info.Exists = true
			info.EntryCount = len(entries)
			var totalSize int64
			for _, e := range entries {
				fe := FileEntry{Name: e.Name(), IsDir: e.IsDir()}
				if !e.IsDir() {
					if fi, err2 := e.Info(); err2 == nil {
						fe.SizeBytes = fi.Size()
						totalSize += fi.Size()
					}
				}
				info.Entries = append(info.Entries, fe)
			}
			info.SizeBytes = totalSize
		}
		categories = append(categories, info)
	}

	writeJSON(w, DebugInfo{
		ModsPath:    modsPath,
		PathExists:  pathExists,
		DefaultPath: config.DefaultKRPModsPath(),
		Categories:  categories,
		StoredMods:  s.store.Count(),
		PackGroups:  s.store.PackGroupCount(),
	})
}

// POST /api/upload-mod/confirm — finalise installation of a pending mod by
// providing the confirmed category.
//
// Request body:
//
//	{ "token": "<pending token>", "category": "tracks" }
//
// The token is found in the InstallResult.InstallPath field returned by
// /api/upload-mod when NeedsReview is true (prefixed with "pending:").
func (s *Server) handleConfirmMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Token    string `json:"token"`
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Token == "" || req.Category == "" {
		writeError(w, http.StatusBadRequest, "token and category are required")
		return
	}

	raw, ok := s.pendingMods.LoadAndDelete(req.Token)
	if !ok {
		writeError(w, http.StatusNotFound, "pending mod not found — token may have expired or already been used")
		return
	}
	pm := raw.(pendingMod)
	defer os.Remove(pm.TmpPath) // clean up temp file regardless of outcome

	result := installer.InstallFileWithCategory(pm.TmpPath, pm.OriginalName, s.cfg.KRPModsPath, req.Category)
	log.Printf("Confirmed install: %s → %s/%s (hash: %s)", pm.OriginalName, req.Category, result.ModName, result.Hash)

	if result.Error == "" && s.supa.Enabled() {
		r2 := result
		go func() {
			if err := s.syncInstallResultToSupabase(r2); err != nil {
				log.Printf("Supabase sync failed for %s: %v", r2.FileName, err)
			}
		}()
	}

	writeJSON(w, result)
}

// newToken returns a random 16-byte hex string used as a pending-mod token.
func newToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// ─────────────────────────────────────────────────────────────────────────────
// Supabase handlers
// ─────────────────────────────────────────────────────────────────────────────

// GET /api/supabase/status — reports whether Supabase is configured.
func (s *Server) handleSupabaseStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	writeJSON(w, map[string]bool{"enabled": s.supa.Enabled()})
}

// GET /api/supabase/ping — tests live connectivity to the Supabase project.
// Returns { configured, reachable, url, error } so the frontend can show
// a meaningful diagnosis when the platform tab is empty.
func (s *Server) handleSupabasePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	type pingResult struct {
		Configured bool   `json:"configured"`
		Reachable  bool   `json:"reachable"`
		URL        string `json:"url,omitempty"`
		Error      string `json:"error,omitempty"`
	}

	if !s.supa.Enabled() {
		writeJSON(w, pingResult{Configured: false, Reachable: false, Error: "Supabase credentials not baked into this build. Run var.bat and rebuild."})
		return
	}

	result := pingResult{Configured: true, URL: s.cfg.SupabaseURL}
	if err := s.supa.Ping(); err != nil {
		result.Error = err.Error()
	} else {
		result.Reachable = true
	}
	writeJSON(w, result)
}

// POST /api/supabase/report-issue — submit a user-reported issue to Supabase.
// Body: { "submitted_by": "DiscordHandle#1234", "issue": "description" }
func (s *Server) handleReportIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.supa.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "Supabase is not configured")
		return
	}

	var body struct {
		SubmittedBy string `json:"submitted_by"`
		Issue       string `json:"issue"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(body.SubmittedBy) == "" {
		writeError(w, http.StatusBadRequest, "submitted_by is required")
		return
	}
	if strings.TrimSpace(body.Issue) == "" {
		writeError(w, http.StatusBadRequest, "issue is required")
		return
	}

	if err := s.supa.ReportIssue(supa.IssueRow{
		SubmittedBy: strings.TrimSpace(body.SubmittedBy),
		Issue:       strings.TrimSpace(body.Issue),
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to submit issue: "+err.Error())
		return
	}

	writeJSON(w, map[string]bool{"submitted": true})
}

// POST /api/supabase/sync-mod — manually push an InstallResult to Supabase.
// Useful for syncing mods that were installed before Supabase was configured.
func (s *Server) handleSupabaseSyncMod(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.supa.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "Supabase is not configured")
		return
	}

	var result installer.InstallResult
	if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if err := s.syncInstallResultToSupabase(result); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, map[string]bool{"synced": true})
}

// GET /api/supabase/verify — scan local mods and check each hash against Supabase.
// Returns a list of components with their verification status.
func (s *Server) handleSupabaseVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.supa.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "Supabase is not configured")
		return
	}

	mods, err := scanner.ScanAll(s.cfg.KRPModsPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	type verifyEntry struct {
		LocalName   string                  `json:"local_name"`
		LocalType   string                  `json:"local_type"`
		LocalHash   string                  `json:"local_hash"`
		RemoteMatch *supa.VerifyHashResult  `json:"remote_match"`
	}

	entries := make([]verifyEntry, 0, len(mods))
	for _, m := range mods {
		entry := verifyEntry{
			LocalName: m.Name,
			LocalType: m.Type,
			LocalHash: m.Hash,
		}
		if result, err := s.supa.VerifyHash(m.Hash); err == nil {
			entry.RemoteMatch = result
		}
		entries = append(entries, entry)
	}

	writeJSON(w, entries)
}

// GET /api/supabase/league?id=<uuid> — fetch a live league manifest from Supabase.
// Returns JSON compatible with the ModPack format (league_name, version, mods[]).
func (s *Server) handleSupabaseLeague(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.supa.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "Supabase is not configured")
		return
	}

	leagueID := r.URL.Query().Get("id")
	if leagueID == "" {
		writeError(w, http.StatusBadRequest, "id query parameter is required")
		return
	}

	raw, err := s.supa.GetLeagueManifest(leagueID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

// GET /api/supabase/league/compliance?id=<league_uuid>
// Scans local mods and checks every hash against the league's required hash
// manifest. Returns a per-component compliance report so the user can see
// exactly which mods are correct, missing, or the wrong version.
func (s *Server) handleLeagueCompliance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.supa.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "Supabase is not configured")
		return
	}

	leagueID := r.URL.Query().Get("id")
	if leagueID == "" {
		writeError(w, http.StatusBadRequest, "id query parameter is required")
		return
	}

	// Fetch the enforced hash manifest for this league from Supabase
	manifest, err := s.supa.GetLeagueRequiredHashes(leagueID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "fetching league hashes: "+err.Error())
		return
	}

	// Scan local mods and build a hash → path lookup
	localMods, err := scanner.ScanAll(s.cfg.KRPModsPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "scanning local mods: "+err.Error())
		return
	}
	localByHash := make(map[string]string, len(localMods)) // hash → local path
	for _, m := range localMods {
		localByHash[m.Hash] = m.Path
	}

	type complianceEntry struct {
		ComponentID    string `json:"component_id"`
		Name           string `json:"name"`
		Type           string `json:"type"`
		InstallPath    string `json:"install_path"`
		PackageName    string `json:"package_name"`
		PackageVersion string `json:"package_version"`
		IsRequired     bool   `json:"is_required"`
		ExpectedHash   string `json:"expected_hash"`
		LocalHash      string `json:"local_hash,omitempty"`
		LocalPath      string `json:"local_path,omitempty"`
		Status         string `json:"status"` // "installed" | "missing" | "outdated"
	}

	entries := make([]complianceEntry, 0, len(manifest.Components))
	allGood := true

	for _, comp := range manifest.Components {
		entry := complianceEntry{
			ComponentID:    comp.ComponentID,
			Name:           comp.Name,
			Type:           comp.Type,
			InstallPath:    comp.InstallPath,
			PackageName:    comp.PackageName,
			PackageVersion: comp.PackageVersion,
			IsRequired:     comp.IsRequired,
			ExpectedHash:   comp.Hash,
		}

		if localPath, ok := localByHash[comp.Hash]; ok {
			entry.Status = "installed"
			entry.LocalHash = comp.Hash
			entry.LocalPath = localPath
		} else {
			// Not found by exact hash — check if something with the same
			// install path exists (would be "outdated" version)
			for _, m := range localMods {
				rel := filepath.ToSlash(filepath.Join(m.Type, filepath.Base(m.Path)))
				if rel == comp.InstallPath {
					entry.Status = "outdated"
					entry.LocalHash = m.Hash
					entry.LocalPath = m.Path
					break
				}
			}
			if entry.Status == "" {
				entry.Status = "missing"
			}
		}

		if entry.Status != "installed" && comp.IsRequired {
			allGood = false
		}
		entries = append(entries, entry)
	}

	writeJSON(w, map[string]interface{}{
		"league_id":   leagueID,
		"league_name": manifest.LeagueName,
		"all_good":    allGood,
		"components":  entries,
	})
}

// ─────────────────────────────────────────────────────────────────────────────
// Supabase sync logic
// ─────────────────────────────────────────────────────────────────────────────

// syncInstallResultToSupabase pushes an InstallResult to Supabase.
//
// Multi-component handling (e.g. Briggs 206 with tyres + chassis + engine):
//   - One mod_packages row is upserted (keyed on exe_hash = overall file hash).
//   - If the result has multiple categories (MultiMod == true), each
//     CategoryDetail produces its own mod_components row.
//   - If it is a single-category result, one mod_components row is written.
//
// Duplicate / older-version handling:
//   - mod_packages uses UPSERT on exe_hash — same file = same hash = same row,
//     so uploading the same file twice is a no-op at the DB level.
//   - A different version of the same mod will have a different hash and will
//     therefore create a new mod_packages row (new exe_hash = new package).
//   - mod_components is upserted on (package_id, hash), so re-uploading the
//     same component under the same package is also a safe no-op.
func (s *Server) syncInstallResultToSupabase(result installer.InstallResult) error {
	// Guard: a valid 64-char hex hash is required. This can be empty if hashing
	// failed (e.g. file deleted between install and sync). Skip silently rather
	// than sending a bad row to Supabase.
	if len(result.Hash) != 64 {
		log.Printf("Supabase: skipping sync for %s — hash is empty or invalid (len=%d)", result.FileName, len(result.Hash))
		return nil
	}

	// Determine the package-level category.
	pkgCategory := result.Category
	if result.MultiMod {
		pkgCategory = "multi"
	}
	// For chassis-only multi-mod packages, mark as multi since they also
	// generate karts components.
	if pkgCategory == "chassis" && result.MultiMod {
		pkgCategory = "multi"
	}
	// Normalise to a valid package_category enum value.
	switch pkgCategory {
	case "tracks":
		pkgCategory = "track"
	case "engines":
		pkgCategory = "engine"
	case "tyres":
		pkgCategory = "tyre"
	case "chassis", "karts":
		pkgCategory = "chassis"
	case "helmets":
		pkgCategory = "helmet"
	case "intakes":
		pkgCategory = "intake"
	case "templates":
		pkgCategory = "template"
	case "bodyworks":
		// Bodywork packs (bodyworks.pkz, bodyworks/ folder) are kart-related
		// in KRP — classify them under karts in the DB.
		pkgCategory = "karts"
	case "multi":
		// already set
	default:
		pkgCategory = "other"
	}

	// Step 1: Pre-submission check — duplicate or new version?
	// This is advisory: the UPSERT on exe_hash is the actual safety net.
	// We log the result so it appears in the console for the uploader.
	if check, err := s.supa.CheckPackageSubmission(result.Hash, result.ModName); err == nil {
		switch check.Status {
		case "duplicate":
			log.Printf("Supabase: %s is a duplicate of existing package %s (id=%s) — skipping sync",
				result.FileName, check.Name, check.PackageID)
			return nil // exact same file already in DB, nothing to do
		case "new_version":
			log.Printf("Supabase: %s is a new version of existing mod '%s' (existing hash=%s)",
				result.FileName, check.ExistingName, check.ExistingHash[:12])
		case "new":
			log.Printf("Supabase: %s is a new package — syncing", result.FileName)
		}
	} else {
		// Non-fatal: log and continue with the upsert
		log.Printf("Supabase: submission check failed (non-fatal): %v", err)
	}

	// Step 2: Upsert the mod_packages row.
	pkg := supa.ModPackageRow{
		Name:        result.ModName,
		Version:     "",      // version unknown from upload alone; admin sets this in dashboard
		Category:    pkgCategory,
		ExeHash:     result.Hash,
		ExeFilename: result.FileName,
		IsPublished: false,   // admin must publish; prevents half-uploaded data going live
		Tags:        []string{},
	}
	if err := s.supa.SyncPackage(pkg); err != nil {
		return fmt.Errorf("sync package row: %w", err)
	}

	// Step 3: Retrieve the package ID so we can attach components to it.
	// We SELECT by exe_hash since we just upserted on that column.
	raw, err := s.supa.Select("mod_packages", map[string]string{"exe_hash": result.Hash})
	if err != nil {
		return fmt.Errorf("fetch package id: %w", err)
	}
	var pkgRows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &pkgRows); err != nil || len(pkgRows) == 0 {
		return fmt.Errorf("could not read package id from Supabase response")
	}
	packageID := pkgRows[0].ID

	// Step 4: Upsert mod_components.
	// For multi-category results, iterate CategoryDetails (one per KRP folder).
	// For single-category results, write one component from the top-level fields.
	//
	// Special case: chassis and karts are closely related in KRP. A physics
	// overhaul with only chassis entries also affects karts (same brand names).
	// We create components for both types so the package is discoverable in
	// both categories.
	if result.MultiMod && len(result.Categories) > 0 {
		for _, cat := range result.Categories {
			for _, modName := range cat.ModNames {
				// Use the per-component directory hash when available so each
				// component gets a unique hash in the DB. Without this, all
				// components share the package hash and upsert on (package_id,hash)
				// collapses them all into a single row.
				compHash := result.Hash
				if cat.Hashes != nil {
					if h, ok := cat.Hashes[modName]; ok && h != "" {
						compHash = h
					}
				}
				compIsRaw := result.IsRaw && compHash == result.Hash // raw only if falling back to pkg hash

				comp := supa.ModComponentRow{
					PackageID:   packageID,
					Name:        modName,
					Type:        cat.Category,
					Hash:        compHash,
					IsRawHash:   compIsRaw,
					InstallPath: cat.Category + "/" + modName,
				}
				if err := s.supa.SyncComponent(comp); err != nil {
					log.Printf("Supabase: sync component %s/%s failed: %v", cat.Category, modName, err)
				}

				// If this is a chassis entry, also create a karts entry
				// since chassis mods are associated with kart brands in KRP.
				if cat.Category == "chassis" {
					kartComp := supa.ModComponentRow{
						PackageID:   packageID,
						Name:        modName,
						Type:        "karts",
						Hash:        compHash,
						IsRawHash:   compIsRaw,
						InstallPath: "karts/" + modName,
					}
					if err := s.supa.SyncComponent(kartComp); err != nil {
						log.Printf("Supabase: sync karts alias for chassis %s failed: %v", modName, err)
					}
				}
			}
		}
	} else {
		// Normalise component type to a valid DB value.
		// "bodyworks" display category → stored as "karts" in DB.
		compType := result.Category
		if compType == "bodyworks" {
			compType = "karts"
		}
		comp := supa.ModComponentRow{
			PackageID:   packageID,
			Name:        result.ModName,
			Type:        compType,
			Hash:        result.Hash,
			IsRawHash:   result.IsRaw,
			InstallPath: result.InstallPath,
		}
		if err := s.supa.SyncComponent(comp); err != nil {
			return fmt.Errorf("sync component row: %w", err)
		}

		// Also create karts entry for single chassis mods
		if result.Category == "chassis" {
			kartComp := supa.ModComponentRow{
				PackageID:   packageID,
				Name:        result.ModName,
				Type:        "karts",
				Hash:        result.Hash,
				IsRawHash:   result.IsRaw,
				InstallPath: "karts/" + result.ModName,
			}
			if err := s.supa.SyncComponent(kartComp); err != nil {
				log.Printf("Supabase: sync karts alias for chassis %s failed: %v", result.ModName, err)
			}
		}
	}

	return nil
}

// ─────────────────────────────────────────────────────────────────────────────
// GET /api/supabase/platform
// ─────────────────────────────────────────────────────────────────────────────
// Returns all leagues + all published packages + their components in one call.
// Used by the Platform tab in the frontend to show what's tracked in Supabase.
//
// Response shape:
//
//	{
//	  "enabled": true,
//	  "leagues": [ { "id", "name", "description", "is_active",
//	                 "components": [LeagueComponentHash, ...] } ],
//	  "packages": [ { "id", "name", "version", "category", "description",
//	                  "download_url", "exe_hash", "is_published", "tags",
//	                  "components": [ModComponentRow+id, ...] } ]
//	}
func (s *Server) handleSupabasePlatform(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	if !s.supa.Enabled() {
		writeJSON(w, map[string]interface{}{"enabled": false, "leagues": nil, "packages": nil})
		return
	}

	// local_status values: "installed" | "outdated" | "missing"
	type componentEntry struct {
		ID          string `json:"id"`
		PackageID   string `json:"package_id"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		Hash        string `json:"hash"`
		IsRawHash   bool   `json:"is_raw_hash"`
		InstallPath string `json:"install_path"`
		LocalStatus string `json:"local_status"` // "installed" | "outdated" | "missing"
		LocalPath   string `json:"local_path,omitempty"`
	}

	type packageEntry struct {
		ID             string           `json:"id"`
		Name           string           `json:"name"`
		Version        string           `json:"version"`
		Category       string           `json:"category"`
		Description    string           `json:"description"`
		DownloadURL    string           `json:"download_url"`
		ExeHash        string           `json:"exe_hash"`
		IsPublished    bool             `json:"is_published"`
		Tags           []string         `json:"tags"`
		Components     []componentEntry `json:"components"`
		LocalInstalled bool             `json:"local_installed"` // true if ALL components installed
	}

	type leagueEntry struct {
		ID          string                     `json:"id"`
		Name        string                     `json:"name"`
		Description string                     `json:"description"`
		IsActive    bool                       `json:"is_active"`
		Components  []supa.LeagueComponentHash `json:"components"`
	}

	// ── 0. Scan local mods and build hash→InstalledMod index ─────────────
	localMods, _ := scanner.ScanAll(s.cfg.KRPModsPath) // non-fatal if path not configured
	localByHash := make(map[string]scanner.InstalledMod, len(localMods))
	for _, m := range localMods {
		if m.Hash != "" {
			localByHash[m.Hash] = m
		}
	}

	// ── 1. Fetch all leagues ───────────────────────────────────────────────
	leagueRaw, err := s.supa.Select("leagues", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "fetching leagues: "+err.Error())
		return
	}
	var rawLeagues []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		IsActive    bool   `json:"is_active"`
	}
	json.Unmarshal(leagueRaw, &rawLeagues)

	leagues := make([]leagueEntry, 0, len(rawLeagues))
	for _, l := range rawLeagues {
		entry := leagueEntry{
			ID:          l.ID,
			Name:        l.Name,
			Description: l.Description,
			IsActive:    l.IsActive,
		}
		if manifest, err := s.supa.GetLeagueRequiredHashes(l.ID); err == nil && manifest != nil {
			entry.Components = manifest.Components
		}
		leagues = append(leagues, entry)
	}

	// ── 2. Fetch all packages (published + unpublished) ──────────────────
	pkgRaw, err := s.supa.Select("mod_packages", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "fetching packages: "+err.Error())
		return
	}
	var rawPkgs []struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Version     string   `json:"version"`
		Category    string   `json:"category"`
		Description string   `json:"description"`
		DownloadURL string   `json:"download_url"`
		ExeHash     string   `json:"exe_hash"`
		IsPublished bool     `json:"is_published"`
		Tags        []string `json:"tags"`
	}
	json.Unmarshal(pkgRaw, &rawPkgs)

	// ── 3. Fetch all components ────────────────────────────────────────────
	compRaw, err := s.supa.Select("mod_components", nil)
	if err != nil {
		log.Printf("Supabase platform: failed to fetch components (non-fatal): %v", err)
	}
	// Use a raw struct matching DB columns for initial parse
	type rawComp struct {
		ID          string `json:"id"`
		PackageID   string `json:"package_id"`
		Name        string `json:"name"`
		Type        string `json:"type"`
		Hash        string `json:"hash"`
		IsRawHash   bool   `json:"is_raw_hash"`
		InstallPath string `json:"install_path"`
	}
	var rawComps []rawComp
	if compRaw != nil {
		json.Unmarshal(compRaw, &rawComps)
	}

	// Index components by package_id, annotating local install status
	compsByPkg := map[string][]componentEntry{}
	for _, c := range rawComps {
		status := "missing"
		localPath := ""
		if localMod, found := localByHash[c.Hash]; found {
			status = "installed"
			localPath = localMod.Path
		}
		compsByPkg[c.PackageID] = append(compsByPkg[c.PackageID], componentEntry{
			ID:          c.ID,
			PackageID:   c.PackageID,
			Name:        c.Name,
			Type:        c.Type,
			Hash:        c.Hash,
			IsRawHash:   c.IsRawHash,
			InstallPath: c.InstallPath,
			LocalStatus: status,
			LocalPath:   localPath,
		})
	}

	packages := make([]packageEntry, 0, len(rawPkgs))
	for _, p := range rawPkgs {
		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}
		comps := compsByPkg[p.ID]
		allInstalled := len(comps) > 0
		for _, c := range comps {
			if c.LocalStatus != "installed" {
				allInstalled = false
				break
			}
		}
		packages = append(packages, packageEntry{
			ID:             p.ID,
			Name:           p.Name,
			Version:        p.Version,
			Category:       p.Category,
			Description:    p.Description,
			DownloadURL:    p.DownloadURL,
			ExeHash:        p.ExeHash,
			IsPublished:    p.IsPublished,
			Tags:           tags,
			Components:     comps,
			LocalInstalled: allInstalled,
		})
	}

	writeJSON(w, map[string]interface{}{
		"enabled":  true,
		"leagues":  leagues,
		"packages": packages,
	})
}
