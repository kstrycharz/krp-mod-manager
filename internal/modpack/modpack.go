package modpack

// ModPack represents a league's collection of required mods.
type ModPack struct {
	LeagueName string `json:"league_name"`
	Version    string `json:"version,omitempty"`
	Mods       []Mod  `json:"mods"`
}

// Mod represents a single mod within a mod pack.
type Mod struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // "track", "kart", "engine", "tyre", "helmet", "other"
	Hash        string `json:"hash"` // SHA-256 content hash
	DownloadURL string `json:"download_url,omitempty"`
	// Subfolder within mods/ where this should be installed (e.g. "tracks/MyTrack")
	InstallPath string `json:"install_path,omitempty"`
}

// ModStatus represents the installation status of a mod on the local system.
type ModStatus struct {
	Mod       Mod    `json:"mod"`
	Installed bool   `json:"installed"`
	LocalHash string `json:"local_hash,omitempty"`
	LocalPath string `json:"local_path,omitempty"`
}

// PackStatus represents the full status of a mod pack on the local system.
type PackStatus struct {
	LeagueName string      `json:"league_name"`
	Version    string      `json:"version,omitempty"`
	Mods       []ModStatus `json:"mods"`
	AllGood    bool        `json:"all_good"`
}
