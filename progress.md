# KRP Content Manager — Progress Log

## Features Implemented

### Core
- [x] Embedded web UI served by Go HTTP server (port 9420)
- [x] Auto-open browser on launch
- [x] Config persistence (`krp-cm-config.json` next to .exe)

### Pack Checker
- [x] Load mod pack JSON from file or URL
- [x] Check against locally installed mods by content hash
- [x] Show installed / missing status per mod
- [x] Download missing mods (with progress bar + toast)

### Installed Mods
- [x] Scan all KRP mod categories (tracks, karts, chassis, engines, intakes, tyres, helmets, templates)
- [x] Group by category with icons and counts
- [x] Hash display per mod
- [x] Raw/encrypted .pkz badge
- [x] **Pack grouping**: multi-component mod packs (e.g. Briggs 206 with engines + chassis + tyres) appear as a single collapsible "Pack" entry instead of multiple separate items

### Pack Creator
- [x] Select installed mods and generate a mod pack JSON
- [x] Download or copy generated JSON

### Install Mods
- [x] Drag-and-drop or browse for .zip/.pkz/.7z files
- [x] Auto-detection of mod type from folder structure, file signatures, filename
- [x] Manual category override
- [x] Pending confirmation flow for uncertain detections
- [x] Supabase hash lookup for instant category detection
- [x] Multi-mod pack installs (e.g. LO206 pack with multiple category folders)
- [x] Progress tracking per file

### Hash Tool
- [x] Compute content hash for any mod file or folder

### Settings
- [x] Change KRP mods folder path (defaults to `Documents\PiBoSo\Kart Racing Pro\mods`)
- [x] **Path existence indicator**: shows green ✓ or red ✗ when settings modal opens
- [x] **Reset to Default button**: restores the default KRP mods path
- [x] Re-scans mods automatically after saving new path

### Debug Tab (new)
- [x] Shows current mods path with existence indicator
- [x] Shows default path when a custom path is active
- [x] Lists all KRP category folders with entry counts and file sizes
- [x] Shows each file/folder entry per category (up to 20, then "+N more")
- [x] Shows mod store stats: total stored mods, pack groups count
- [x] Refresh button

### Platform (Supabase)
- [x] League compliance checking
- [x] Mod library browser with local install status
- [x] Upload syncs to Supabase automatically

### Mod Pack Grouping (Backend)
- [x] `PackGroup` tracking in mod store — records which components belong to a single pack
- [x] Component hashes stored per CategoryDetail after installation
- [x] Server annotates scan results with `pack_name` from pack groups
- [x] `GET /api/debug/folders` endpoint for folder inspection

## Architecture

```
krp-content-manager.exe
├── frontend/         Embedded HTML/CSS/JS (Go embed)
│   ├── index.html
│   ├── style.css
│   └── app.js
└── internal/
    ├── config/       Config load/save (krp-cm-config.json)
    ├── downloader/   HTTP file downloader
    ├── hasher/       Content hash (SHA-256, zip-aware)
    ├── installer/    Zip/pkz/7z detection and extraction
    ├── modpack/      ModPack JSON schema
    ├── modstore/     Persistent mod store (krp-cm-modstore.json)
    ├── scanner/      Filesystem scanner
    ├── server/       HTTP API handlers
    └── supabase/     Supabase REST client
```

## Known Limitations / Future Work
- Pack grouping only applies to mods installed via the Install Mods tab (not pre-existing mods)
  - To group existing mods, they would need to be re-installed or the pack groups JSON manually edited
- Debug tab shows file sizes for loose files only (directory sizes not computed to avoid performance hit)
- .7z extraction requires 7-Zip to be installed on the system
