// KRP Content Manager Frontend

const API = '';

// State
let installedMods = [];
let currentPack = null;
let currentPackStatus = null;

// --- Tabs ---
document.querySelectorAll('.tab').forEach(tab => {
    tab.addEventListener('click', () => {
        document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
        document.querySelectorAll('.tab-content').forEach(tc => tc.classList.remove('active'));
        tab.classList.add('active');
        document.getElementById(tab.dataset.tab).classList.add('active');
    });
});

// --- Settings Modal ---
const settingsModal = document.getElementById('settings-modal');
let _settingsDefaultPath = '';

document.getElementById('btn-settings').addEventListener('click', async () => {
    try {
        const [cfgResp, dbgResp] = await Promise.all([
            fetch(`${API}/api/config`),
            fetch(`${API}/api/debug/folders`)
        ]);
        const cfg = await cfgResp.json();
        const dbg = await dbgResp.json();
        _settingsDefaultPath = dbg.default_path || '';
        document.getElementById('settings-mods-path').value = cfg.krp_mods_path;
        document.getElementById('settings-default-hint').textContent =
            'Default: ' + (_settingsDefaultPath || 'Documents\\PiBoSo\\Kart Racing Pro\\mods');
        updateSettingsPathStatus(dbg.path_exists, cfg.krp_mods_path);
    } catch {
        const resp = await fetch(`${API}/api/config`);
        const cfg = await resp.json();
        document.getElementById('settings-mods-path').value = cfg.krp_mods_path;
        updateSettingsPathStatus(null, cfg.krp_mods_path);
    }
    settingsModal.classList.remove('hidden');
});

function updateSettingsPathStatus(exists, path) {
    const el = document.getElementById('settings-path-status');
    if (exists === true) {
        el.innerHTML = '<span class="path-status path-ok">&#10003; Path found</span>';
    } else if (exists === false) {
        el.innerHTML = '<span class="path-status path-bad">&#10005; Path not found — mods folder does not exist at this location</span>';
    } else {
        el.innerHTML = '';
    }
}

document.getElementById('btn-settings-cancel').addEventListener('click', () => {
    settingsModal.classList.add('hidden');
});

document.getElementById('btn-settings-reset').addEventListener('click', () => {
    if (_settingsDefaultPath) {
        document.getElementById('settings-mods-path').value = _settingsDefaultPath;
        updateSettingsPathStatus(null, _settingsDefaultPath);
    }
});

document.getElementById('btn-settings-save').addEventListener('click', async () => {
    const path = document.getElementById('settings-mods-path').value.trim();
    const saveBtn = document.getElementById('btn-settings-save');
    saveBtn.disabled = true;
    saveBtn.textContent = 'Saving…';
    try {
        await fetch(`${API}/api/config`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ krp_mods_path: path })
        });
        settingsModal.classList.add('hidden');
        scanMods(); // Re-scan with the new path
    } finally {
        saveBtn.disabled = false;
        saveBtn.textContent = 'Save';
    }
});

// --- Pack Checker ---
document.getElementById('pack-file-input').addEventListener('change', async (e) => {
    const file = e.target.files[0];
    if (!file) return;
    const text = await file.text();
    try {
        const pack = JSON.parse(text);
        await loadPack(pack);
    } catch (err) {
        alert('Invalid JSON file: ' + err.message);
    }
});

document.getElementById('btn-load-url').addEventListener('click', async () => {
    const url = document.getElementById('pack-url-input').value.trim();
    if (!url) return;
    try {
        const resp = await fetch(url);
        const pack = await resp.json();
        await loadPack(pack);
    } catch (err) {
        alert('Failed to load mod pack from URL: ' + err.message);
    }
});

async function loadPack(pack) {
    currentPack = pack;
    const resp = await fetch(`${API}/api/check`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(pack)
    });
    currentPackStatus = await resp.json();
    renderPackStatus(currentPackStatus);
}

function renderPackStatus(status) {
    const container = document.getElementById('pack-status');
    container.classList.remove('hidden');

    document.getElementById('pack-league-name').textContent = status.league_name;

    const versionBadge = document.getElementById('pack-version');
    if (status.version) {
        versionBadge.textContent = 'v' + status.version;
        versionBadge.className = 'badge badge-info';
        versionBadge.classList.remove('hidden');
    } else {
        versionBadge.classList.add('hidden');
    }

    const overallBadge = document.getElementById('pack-overall-status');
    if (status.all_good) {
        overallBadge.textContent = 'All Installed';
        overallBadge.className = 'badge badge-success';
    } else {
        const missing = status.mods.filter(m => !m.installed).length;
        overallBadge.textContent = `${missing} Missing`;
        overallBadge.className = 'badge badge-error';
    }

    const list = document.getElementById('pack-mod-list');
    list.innerHTML = '';

    for (const ms of status.mods) {
        const item = document.createElement('div');
        item.className = 'mod-item';
        item.innerHTML = `
            <div class="mod-icon ${ms.mod.type}">${typeIcon(ms.mod.type)}</div>
            <div class="mod-info">
                <div class="mod-name">${escapeHtml(ms.mod.name)}</div>
                <div class="mod-meta">${ms.mod.type}${ms.local_path ? ' &middot; ' + escapeHtml(ms.local_path) : ''}</div>
                <div class="mod-hash" title="${ms.mod.hash}">${ms.mod.hash}</div>
            </div>
            <div class="mod-status">
                ${ms.installed
                    ? '<span class="badge badge-success">Installed</span>'
                    : '<span class="badge badge-error">Missing</span>'}
            </div>
            <div class="mod-actions">
                ${!ms.installed && ms.mod.download_url
                    ? `<button class="btn btn-primary btn-sm" onclick="downloadMod('${escapeAttr(JSON.stringify(ms.mod))}')">Download</button>`
                    : ''}
            </div>
        `;
        list.appendChild(item);
    }

    // Show/hide download all button
    const downloadBtn = document.getElementById('btn-download-missing');
    const hasMissing = status.mods.some(m => !m.installed && m.download_url);
    if (hasMissing) {
        downloadBtn.classList.remove('hidden');
    } else {
        downloadBtn.classList.add('hidden');
    }
}

document.getElementById('btn-download-missing').addEventListener('click', async () => {
    if (!currentPackStatus) return;
    const missing = currentPackStatus.mods.filter(m => !m.installed && m.mod.download_url);
    if (missing.length === 0) return;

    // Show progress bar
    const progressWrap = document.getElementById('pack-progress-wrap');
    const progressBar = document.getElementById('pack-progress-bar');
    const progressText = document.getElementById('pack-progress-text');
    progressWrap.classList.remove('hidden');

    for (let i = 0; i < missing.length; i++) {
        const pct = Math.round(((i) / missing.length) * 100);
        progressBar.style.width = pct + '%';
        progressText.textContent = `Downloading ${i + 1} of ${missing.length}: ${missing[i].mod.name}`;
        await startDownload(missing[i].mod);
    }
    progressBar.style.width = '100%';
    progressText.textContent = `All ${missing.length} downloads started. Waiting for completion...`;
    pollDownloads();
});

async function downloadMod(modJson) {
    const mod = JSON.parse(modJson);
    await startDownload(mod);
    pollDownloads();
}

async function startDownload(mod) {
    await fetch(`${API}/api/download`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ mod })
    });
}

let pollInterval = null;
function pollDownloads() {
    const toast = document.getElementById('download-toast');
    toast.classList.remove('hidden');

    if (pollInterval) clearInterval(pollInterval);
    pollInterval = setInterval(async () => {
        const resp = await fetch(`${API}/api/download-status`);
        const statuses = await resp.json();
        if (!statuses || statuses.length === 0) {
            toast.classList.add('hidden');
            clearInterval(pollInterval);
            pollInterval = null;
            return;
        }

        const content = document.getElementById('download-toast-content');
        content.innerHTML = '<strong style="font-size:13px;">Downloads</strong>';
        let allDone = true;
        for (const s of statuses) {
            allDone = allDone && (s.status === 'done' || s.status === 'error');
            content.innerHTML += `
                <div class="download-item">
                    <span class="status-dot ${s.status}"></span>
                    <span>${escapeHtml(s.mod_name)}</span>
                    <span style="color:var(--text-muted);margin-left:auto;">${s.status}${s.error ? ': ' + escapeHtml(s.error) : ''}</span>
                </div>
            `;
        }

        if (allDone) {
            clearInterval(pollInterval);
            pollInterval = null;
            setTimeout(() => {
                toast.classList.add('hidden');
                // Re-check the pack
                if (currentPack) loadPack(currentPack);
            }, 3000);
        }
    }, 1000);
}

// --- Installed Mods ---
document.getElementById('btn-rescan').addEventListener('click', scanMods);

async function scanMods() {
    const list = document.getElementById('installed-mod-list');
    list.innerHTML = '<p class="placeholder">Scanning...</p>';

    const resp = await fetch(`${API}/api/scan`);
    installedMods = await resp.json();

    if (!installedMods || installedMods.length === 0) {
        list.innerHTML = '<p class="placeholder">No mods found. Check your KRP mods path in settings.</p>';
        updateCreatorModList();
        return;
    }

    // Separate pack components from standalone mods
    const packMods = installedMods.filter(m => m.pack_name);
    const standaloneMods = installedMods.filter(m => !m.pack_name);

    // Group pack components by pack_name
    const packs = {};
    for (const mod of packMods) {
        if (!packs[mod.pack_name]) packs[mod.pack_name] = [];
        packs[mod.pack_name].push(mod);
    }

    list.innerHTML = '';

    // --- Mod Packs section ---
    if (Object.keys(packs).length > 0) {
        const packsSection = document.createElement('div');
        packsSection.className = 'mod-category';
        packsSection.innerHTML = `<h3 class="category-header"><span class="mod-icon other" style="display:inline-flex;width:24px;height:24px;font-size:11px;">&#9707;</span> Mod Packs <span class="category-count">${Object.keys(packs).length}</span></h3>`;

        for (const [packName, components] of Object.entries(packs)) {
            const card = document.createElement('div');
            card.className = 'pack-install-card';

            // Build component rows
            const compRows = components.map(c => {
                const formatLabel = c.is_raw_hash ? 'encrypted .pkz' : (c.is_zip ? '.zip' : 'folder');
                return `
                    <div class="pack-comp-row">
                        <span class="mod-icon ${c.type}" style="width:22px;height:22px;font-size:10px;flex-shrink:0;">${typeIcon(c.type)}</span>
                        <span class="pack-comp-name">${escapeHtml(c.name)}</span>
                        <span class="pack-comp-type">${escapeHtml(c.type)}</span>
                        <span class="pack-comp-format">${formatLabel}</span>
                    </div>`;
            }).join('');

            // Collect unique types for summary
            const types = [...new Set(components.map(c => c.type))];
            const typeSummary = types.map(t =>
                `<span class="mod-icon ${t}" style="display:inline-flex;width:20px;height:20px;font-size:9px;vertical-align:middle;">${typeIcon(t)}</span>`
            ).join('');

            card.innerHTML = `
                <div class="pack-card-header" onclick="this.parentElement.classList.toggle('expanded')">
                    <span class="mod-icon other" style="width:32px;height:32px;font-size:13px;flex-shrink:0;">&#9707;</span>
                    <div class="mod-info">
                        <div class="mod-name">${escapeHtml(packName)} <span class="badge badge-info" style="font-size:11px;">Pack</span></div>
                        <div class="mod-meta">${components.length} component${components.length !== 1 ? 's' : ''} &middot; ${typeSummary}</div>
                    </div>
                    <span class="pack-expand-icon" style="font-size:10px;color:var(--text-muted);">&#9660;</span>
                </div>
                <div class="pack-card-body">${compRows}</div>
            `;
            packsSection.appendChild(card);
        }
        list.appendChild(packsSection);
    }

    // --- Individual category sections for standalone mods ---
    const grouped = {};
    for (const mod of standaloneMods) {
        const cat = mod.type || 'other';
        if (!grouped[cat]) grouped[cat] = [];
        grouped[cat].push(mod);
    }

    for (const cat of TYPE_ORDER) {
        if (!grouped[cat] || grouped[cat].length === 0) continue;
        const section = document.createElement('div');
        section.className = 'mod-category';
        section.innerHTML = `<h3 class="category-header"><span class="mod-icon ${cat}" style="display:inline-flex;width:24px;height:24px;font-size:11px;">${typeIcon(cat)}</span> ${TYPE_LABELS[cat] || cat} <span class="category-count">${grouped[cat].length}</span></h3>`;

        for (const mod of grouped[cat]) {
            const item = document.createElement('div');
            item.className = 'mod-item';
            const formatLabel = mod.is_raw_hash ? 'encrypted .pkz' : (mod.is_zip ? '.zip' : 'folder');
            const rawBadge = mod.is_raw_hash ? ' <span class="badge badge-warning" title="Encrypted PiBoSo .pkz - hashed as raw file">raw</span>' : '';
            item.innerHTML = `
                <div class="mod-icon ${mod.type}">${typeIcon(mod.type)}</div>
                <div class="mod-info">
                    <div class="mod-name">${escapeHtml(mod.name)}${rawBadge}</div>
                    <div class="mod-meta">${formatLabel} &middot; ${escapeHtml(mod.path)}</div>
                    <div class="mod-hash" title="${mod.hash}">${mod.hash}</div>
                </div>
            `;
            section.appendChild(item);
        }
        list.appendChild(section);
    }

    if (list.children.length === 0) {
        list.innerHTML = '<p class="placeholder">No mods found. Check your KRP mods path in settings.</p>';
    }

    updateCreatorModList();
}

// --- Pack Creator ---
function updateCreatorModList() {
    const container = document.getElementById('creator-mod-select');
    const btn = document.getElementById('btn-generate-pack');

    if (!installedMods || installedMods.length === 0) {
        container.innerHTML = '<p class="placeholder">Scan installed mods first from the "Installed Mods" tab.</p>';
        btn.disabled = true;
        return;
    }

    // Group for creator too
    const grouped = {};
    for (const mod of installedMods) {
        const cat = mod.type || 'other';
        if (!grouped[cat]) grouped[cat] = [];
        grouped[cat].push(mod);
    }

    container.innerHTML = '';
    for (const cat of TYPE_ORDER) {
        if (!grouped[cat] || grouped[cat].length === 0) continue;
        const section = document.createElement('div');
        section.className = 'mod-category';
        section.innerHTML = `<h3 class="category-header"><span class="mod-icon ${cat}" style="display:inline-flex;width:24px;height:24px;font-size:11px;">${typeIcon(cat)}</span> ${TYPE_LABELS[cat] || cat} <span class="category-count">${grouped[cat].length}</span></h3>`;

        for (const mod of grouped[cat]) {
            const item = document.createElement('div');
            item.className = 'mod-item';
            const relPath = mod.type + '/' + mod.name + (mod.is_zip ? '.pkz' : '');
            item.innerHTML = `
                <input type="checkbox" value="${escapeAttr(relPath)}" data-hash="${mod.hash}" data-name="${escapeAttr(mod.name)}" data-type="${mod.type}" />
                <div class="mod-icon ${mod.type}">${typeIcon(mod.type)}</div>
                <div class="mod-info">
                    <div class="mod-name">${escapeHtml(mod.name)}</div>
                    <div class="mod-meta">${mod.type}</div>
                </div>
            `;
            section.appendChild(item);
        }
        container.appendChild(section);
    }
    btn.disabled = false;
}

document.getElementById('btn-generate-pack').addEventListener('click', () => {
    const leagueName = document.getElementById('creator-league-name').value.trim();
    const version = document.getElementById('creator-version').value.trim();

    if (!leagueName) {
        alert('Please enter a league name.');
        return;
    }

    const checked = document.querySelectorAll('#creator-mod-select input[type="checkbox"]:checked');
    if (checked.length === 0) {
        alert('Please select at least one mod.');
        return;
    }

    const pack = {
        league_name: leagueName,
        version: version || undefined,
        mods: []
    };

    checked.forEach(cb => {
        pack.mods.push({
            name: cb.dataset.name,
            type: cb.dataset.type,
            hash: cb.dataset.hash,
            download_url: '',
            install_path: cb.value
        });
    });

    const json = JSON.stringify(pack, null, 2);
    document.getElementById('creator-json').value = json;
    document.getElementById('creator-output').classList.remove('hidden');
});

document.getElementById('btn-copy-json').addEventListener('click', () => {
    const textarea = document.getElementById('creator-json');
    navigator.clipboard.writeText(textarea.value);
});

document.getElementById('btn-download-json').addEventListener('click', () => {
    const json = document.getElementById('creator-json').value;
    const leagueName = document.getElementById('creator-league-name').value.trim() || 'modpack';
    const blob = new Blob([json], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `${leagueName.replace(/\s+/g, '_').toLowerCase()}_modpack.json`;
    a.click();
    URL.revokeObjectURL(url);
});

// --- Install Mods (Upload) ---
const dropZone = document.getElementById('upload-drop-zone');
const uploadFileInput = document.getElementById('upload-file-input');

dropZone.addEventListener('dragover', (e) => {
    e.preventDefault();
    dropZone.classList.add('drag-over');
});

dropZone.addEventListener('dragleave', () => {
    dropZone.classList.remove('drag-over');
});

dropZone.addEventListener('drop', (e) => {
    e.preventDefault();
    dropZone.classList.remove('drag-over');
    const files = Array.from(e.dataTransfer.files).filter(f => {
        const n = f.name.toLowerCase();
        return n.endsWith('.zip') || n.endsWith('.pkz') || n.endsWith('.7z');
    });
    if (files.length > 0) uploadMods(files);
});

uploadFileInput.addEventListener('change', (e) => {
    const files = Array.from(e.target.files);
    if (files.length > 0) uploadMods(files);
    uploadFileInput.value = ''; // reset so same file can be re-selected
});

document.getElementById('btn-clear-results').addEventListener('click', () => {
    document.getElementById('upload-result-list').innerHTML = '';
    document.getElementById('upload-queue').classList.add('hidden');
});

document.getElementById('btn-rescan-after-install').addEventListener('click', () => {
    scanMods();
    // Switch to installed mods tab
    document.querySelectorAll('.tab').forEach(t => t.classList.remove('active'));
    document.querySelectorAll('.tab-content').forEach(tc => tc.classList.remove('active'));
    document.querySelector('[data-tab="installed-mods"]').classList.add('active');
    document.getElementById('installed-mods').classList.add('active');
});

async function uploadMods(files) {
    const resultList = document.getElementById('upload-result-list');
    const queuePanel = document.getElementById('upload-queue');
    queuePanel.classList.remove('hidden');
    const overrideCategory = document.getElementById('upload-category-override').value;

    // Show progress bar
    const progressWrap = document.getElementById('install-progress-wrap');
    const progressBar = document.getElementById('install-progress-bar');
    const progressText = document.getElementById('install-progress-text');
    progressWrap.classList.remove('hidden');

    // Add pending items immediately
    const pendingItems = {};
    for (const file of files) {
        const id = 'upload-' + Date.now() + '-' + Math.random().toString(36).slice(2);
        const item = document.createElement('div');
        item.className = 'mod-item upload-pending';
        item.id = id;
        item.innerHTML = `
            <div class="upload-spinner"></div>
            <div class="mod-info">
                <div class="mod-name">${escapeHtml(file.name)}</div>
                <div class="mod-meta">Queued...</div>
            </div>
        `;
        resultList.prepend(item);
        pendingItems[file.name] = id;
    }

    // Upload files one at a time for progress tracking
    for (let i = 0; i < files.length; i++) {
        const file = files[i];
        const pct = Math.round((i / files.length) * 100);
        progressBar.style.width = pct + '%';
        progressText.textContent = `Installing ${i + 1} of ${files.length}: ${file.name}`;

        // Update the pending item to show it's active
        const pendingId = pendingItems[file.name];
        const pendingItem = document.getElementById(pendingId);
        if (pendingItem) {
            const metaEl = pendingItem.querySelector('.mod-meta');
            if (metaEl) metaEl.textContent = 'Installing...';
        }

        const formData = new FormData();
        formData.append('mods', file);
        if (overrideCategory) {
            formData.append('category', overrideCategory);
        }

        try {
            const resp = await fetch(`${API}/api/upload-mod`, {
                method: 'POST',
                body: formData
            });
            const results = await resp.json();

            if (results.error) {
                const item = document.getElementById(pendingId);
                if (item) renderUploadError(item, file.name, results.error);
                continue;
            }

            for (const result of results) {
                const id = pendingItems[result.file_name];
                const item = id ? document.getElementById(id) : document.createElement('div');
                if (!id) {
                    item.className = 'mod-item';
                    resultList.prepend(item);
                }
                renderUploadResult(item, result);
            }
        } catch (err) {
            const item = document.getElementById(pendingId);
            if (item) renderUploadError(item, file.name, err.message);
        }
    }

    progressBar.style.width = '100%';
    progressText.textContent = `Done — ${files.length} file${files.length !== 1 ? 's' : ''} processed`;
    setTimeout(() => { progressWrap.classList.add('hidden'); }, 3000);
}

function renderUploadResult(item, result) {
    item.classList.remove('upload-pending');

    // ── NeedsReview: file held server-side, user must confirm category ──
    if (result.install_path && result.install_path.startsWith('pending:')) {
        const token = result.install_path.slice('pending:'.length);
        const suggestedCat = result.category || '';
        const suggestedIcon = suggestedCat ? typeIcon(suggestedCat) : '&#8263;';
        const suggestedClass = suggestedCat || 'other';
        item.classList.add('upload-review');
        item.innerHTML = `
            <div class="mod-icon ${suggestedClass}">${suggestedIcon}</div>
            <div class="mod-info">
                <div class="mod-name">${escapeHtml(result.file_name)} <span class="badge badge-review">Review needed</span></div>
                <div class="mod-meta" style="color:var(--warning);">
                    ${suggestedCat
                        ? `Auto-detected as <strong>${escapeHtml(suggestedCat)}</strong> — please confirm or select a different type.`
                        : "Auto-detection couldn't determine the mod type. Please select the correct category to install."}
                </div>
            </div>
            <div class="mod-status">
                <button class="btn btn-primary btn-sm" id="confirm-btn-${escapeAttr(token)}">
                    ${suggestedCat ? 'Confirm / Change' : 'Select Type'}
                </button>
            </div>
        `;
        // Wire up the confirm button
        document.getElementById(`confirm-btn-${token}`).addEventListener('click', () => {
            openCategoryModal(token, result.file_name, item, suggestedCat);
        });
        return;
    }

    // ── Normal installed result ──
    const hasError = !!result.error;
    const rawBadge = result.is_raw_hash ? ' <span class="badge badge-warning" title="Encrypted .pkz - hashed as raw file">raw</span>' : '';

    // Build per-category breakdown for multi-category zips
    let catBreakdown = '';
    if (result.categories && result.categories.length > 0) {
        const sections = result.categories.map(cd => {
            const icon = `<span class="mod-icon ${cd.category}" style="display:inline-flex;width:20px;height:20px;font-size:10px;margin-right:4px;vertical-align:middle;">${typeIcon(cd.category)}</span>`;
            const names = cd.mod_names.map(n => escapeHtml(n)).join(', ');
            return `<div class="install-cat-row">${icon}<strong>${escapeHtml(cd.category)}</strong> (${cd.mod_names.length}): <span style="color:var(--text-muted);">${names}</span></div>`;
        }).join('');
        catBreakdown = `<div class="install-breakdown">${sections}</div>`;
    }

    // Pick first category icon for the main card
    const firstCat = (result.categories && result.categories.length > 0) ? result.categories[0].category : (result.category || 'other');

    // Detection method badge
    const detectedByMap = {
        folder_structure: 'Folder layout',
        file_signature: 'File signatures',
        filename: 'Filename guess',
        fallback: 'Best guess',
        '': '',
    };
    const detectedLabel = detectedByMap[result.detected_by] || result.detected_by || '';
    const detectedBadge = detectedLabel ? `<span class="badge badge-info" style="font-size:10px;" title="Detected by: ${detectedLabel}">${detectedLabel}</span>` : '';

    // DB status badge
    const dbBadge = result.found_in_db
        ? `<span class="badge badge-success" style="font-size:10px;">Known in DB</span>`
        : `<span class="badge badge-warning" style="font-size:10px;">New to DB</span>`;

    item.innerHTML = `
        <div class="mod-icon ${firstCat}">${typeIcon(firstCat)}</div>
        <div class="mod-info">
            <div class="mod-name">${escapeHtml(result.file_name)}${rawBadge} ${detectedBadge} ${dbBadge}</div>
            <div class="mod-meta">
                ${result.category ? escapeHtml(result.category) : 'unknown'}
                ${result.install_path ? ' &middot; ' + escapeHtml(result.install_path) : ''}
                ${result.found_in_db && result.db_mod_name ? ' &middot; DB: ' + escapeHtml(result.db_mod_name) : ''}
                ${hasError ? '<br><span style="color:var(--warning);">' + escapeHtml(result.error) + '</span>' : ''}
            </div>
            ${catBreakdown}
            ${result.hash ? `<div class="mod-hash" title="${result.hash}">${result.hash}</div>` : ''}
        </div>
        <div class="mod-status">
            ${hasError
                ? '<span class="badge badge-warning">Installed*</span>'
                : '<span class="badge badge-success">Installed</span>'}
        </div>
    `;
}

// --- Category Confirm Modal ---

const categoryModal = document.getElementById('category-modal');
let _confirmResolve = null; // resolves with chosen category string or null

document.getElementById('btn-category-cancel').addEventListener('click', () => {
    closeCategoryModal(null);
});

document.getElementById('category-grid').addEventListener('click', (e) => {
    const btn = e.target.closest('.cat-btn');
    if (btn && btn.dataset.cat) {
        closeCategoryModal(btn.dataset.cat);
    }
});

function openCategoryModal(token, fileName, resultItem, suggestedCategory) {
    document.getElementById('category-modal-filename').textContent = fileName;

    // Adjust hint based on file type
    const hint = document.getElementById('category-modal-hint');
    if (fileName && fileName.toLowerCase().endsWith('.7z')) {
        hint.textContent = '.7z archives can\u2019t be inspected automatically. If 7-Zip is installed the contents will be extracted; otherwise the archive is copied as-is. Select the correct mod type to install into the right folder.';
    } else if (suggestedCategory) {
        hint.textContent = `Auto-detected as "${suggestedCategory}" — confirm this selection or choose a different category.`;
    } else {
        hint.textContent = 'This mod wasn\u2019t found in the Supabase database and its type couldn\u2019t be auto-detected. Select the correct category to install it in the right folder.';
    }

    // Highlight suggested category button
    const catBtns = document.querySelectorAll('#category-grid .cat-btn');
    catBtns.forEach(btn => {
        btn.classList.remove('cat-btn-suggested');
        if (suggestedCategory && btn.dataset.cat === suggestedCategory) {
            btn.classList.add('cat-btn-suggested');
        }
    });

    categoryModal.classList.remove('hidden');

    // Show spinner on the result item while waiting
    const btn = document.getElementById(`confirm-btn-${token}`);
    if (btn) btn.disabled = true;

    // Return a promise that resolves when user picks or cancels
    new Promise(resolve => { _confirmResolve = resolve; })
        .then(async (chosenCat) => {
            if (!chosenCat) {
                // User cancelled — re-enable the button
                if (btn) btn.disabled = false;
                return;
            }
            // Replace button with spinner while confirming
            const statusDiv = resultItem.querySelector('.mod-status');
            if (statusDiv) {
                statusDiv.innerHTML = '<div class="upload-spinner"></div>';
            }
            try {
                const resp = await fetch(`${API}/api/upload-mod/confirm`, {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ token, category: chosenCat })
                });
                const confirmed = await resp.json();
                // Re-render the item as a normal installed result
                resultItem.classList.remove('upload-review');
                renderUploadResult(resultItem, confirmed);
            } catch (err) {
                if (statusDiv) {
                    statusDiv.innerHTML = `<span class="badge badge-error">Failed</span>`;
                }
                const infoDiv = resultItem.querySelector('.mod-meta');
                if (infoDiv) infoDiv.innerHTML += `<br><span style="color:var(--error);">${escapeHtml(err.message)}</span>`;
                if (btn) btn.disabled = false;
            }
        });
}

function closeCategoryModal(chosenCat) {
    categoryModal.classList.add('hidden');
    if (_confirmResolve) {
        _confirmResolve(chosenCat);
        _confirmResolve = null;
    }
}

function renderUploadError(item, fileName, errorMsg) {
    item.classList.remove('upload-pending');
    item.innerHTML = `
        <div class="mod-icon other">!</div>
        <div class="mod-info">
            <div class="mod-name">${escapeHtml(fileName)}</div>
            <div class="mod-meta" style="color:var(--error);">${escapeHtml(errorMsg)}</div>
        </div>
        <div class="mod-status"><span class="badge badge-error">Failed</span></div>
    `;
}

// --- Hash Tool ---
document.getElementById('btn-hash').addEventListener('click', async () => {
    const path = document.getElementById('hash-path').value.trim();
    if (!path) return;

    const resultDiv = document.getElementById('hash-result');
    const hashValue = document.getElementById('hash-value');
    hashValue.textContent = 'Computing...';
    resultDiv.classList.remove('hidden');

    try {
        const resp = await fetch(`${API}/api/hash`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ path })
        });
        const data = await resp.json();
        if (data.error) {
            hashValue.textContent = 'Error: ' + data.error;
        } else {
            hashValue.textContent = data.hash;
        }
    } catch (err) {
        hashValue.textContent = 'Error: ' + err.message;
    }
});

document.getElementById('btn-copy-hash').addEventListener('click', () => {
    const hash = document.getElementById('hash-value').textContent;
    navigator.clipboard.writeText(hash);
});

// --- Platform Tab ---

let platformData = null; // cached response from /api/supabase/platform

// Load when the tab is first activated
document.querySelector('[data-tab="platform"]').addEventListener('click', () => {
    if (!platformData) loadPlatform();
});

document.getElementById('btn-platform-refresh').addEventListener('click', () => {
    platformData = null;
    loadPlatform();
});

document.getElementById('btn-platform-ping').addEventListener('click', async () => {
    const btn = document.getElementById('btn-platform-ping');
    const resultEl = document.getElementById('platform-ping-result');
    btn.disabled = true;
    btn.textContent = 'Testing…';
    resultEl.className = 'platform-ping-result';
    resultEl.textContent = '';

    try {
        const resp = await fetch(`${API}/api/supabase/ping`);
        const data = await resp.json();
        resultEl.classList.remove('hidden');
        if (data.reachable) {
            resultEl.classList.add('ping-ok');
            resultEl.innerHTML = `&#10003; Connected to <code>${escapeHtml(data.url)}</code>`;
        } else if (data.configured) {
            resultEl.classList.add('ping-fail');
            resultEl.innerHTML = `&#10005; Configured but unreachable &mdash; <code>${escapeHtml(data.url)}</code><br><small>${escapeHtml(data.error)}</small>`;
        } else {
            resultEl.classList.add('ping-fail');
            resultEl.innerHTML = `&#10005; ${escapeHtml(data.error)}`;
        }
    } catch (err) {
        resultEl.classList.remove('hidden');
        resultEl.classList.add('ping-fail');
        resultEl.textContent = `Error: ${err.message}`;
    } finally {
        btn.disabled = false;
        btn.innerHTML = '&#128268; Test Connection';
    }
});

// Live search filter
document.getElementById('platform-search').addEventListener('input', (e) => {
    if (platformData) renderPlatformPackages(platformData.packages, e.target.value.trim().toLowerCase());
});

async function loadPlatform() {
    const loading = document.getElementById('platform-loading');
    const offNotice = document.getElementById('platform-supabase-off');
    const leaguesSec = document.getElementById('platform-leagues-section');
    const pkgsSec = document.getElementById('platform-packages-section');

    loading.classList.remove('hidden');
    leaguesSec.classList.add('hidden');
    pkgsSec.classList.add('hidden');
    offNotice.classList.add('hidden');

    try {
        const resp = await fetch(`${API}/api/supabase/platform`);
        const data = await resp.json();
        platformData = data;

        loading.classList.add('hidden');

        if (!data.enabled) {
            offNotice.classList.remove('hidden');
            return;
        }

        renderPlatformLeagues(data.leagues || []);
        renderPlatformPackages(data.packages || [], '');

        leaguesSec.classList.remove('hidden');
        pkgsSec.classList.remove('hidden');
    } catch (err) {
        loading.classList.add('hidden');
        offNotice.classList.remove('hidden');
        offNotice.innerHTML = `<span class="platform-disabled-icon">&#9888;</span> Failed to load platform data: ${escapeHtml(err.message)}`;
    }
}

function renderPlatformLeagues(leagues) {
    const list = document.getElementById('platform-leagues-list');
    const countBadge = document.getElementById('platform-league-count');
    countBadge.textContent = leagues.length + ' league' + (leagues.length !== 1 ? 's' : '');

    if (leagues.length === 0) {
        list.innerHTML = '<p class="placeholder" style="grid-column:1/-1;">No leagues found in Supabase. Create one via the Supabase dashboard.</p>';
        return;
    }

    list.innerHTML = '';
    for (const league of leagues) {
        const comps = league.components || [];
        // Group components by type for stats
        const typeSet = new Set(comps.map(c => c.type));
        const reqCount = comps.filter(c => c.is_required).length;

        // Build component rows (max 6 shown, then "+N more")
        const MAX_COMPS = 6;
        let compRows = '';
        const shown = comps.slice(0, MAX_COMPS);
        for (const c of shown) {
            compRows += `
                <div class="league-component-row">
                    <span class="mod-icon ${c.type}">${typeIcon(c.type)}</span>
                    <span class="league-component-name" title="${escapeHtml(c.name)}">${escapeHtml(c.name)}</span>
                    <span class="league-component-pkg">${escapeHtml(c.package_name || '')}${c.package_version ? ' v' + escapeHtml(c.package_version) : ''}</span>
                </div>`;
        }
        if (comps.length > MAX_COMPS) {
            compRows += `<div style="font-size:11px;color:var(--text-muted);padding-top:4px;">+${comps.length - MAX_COMPS} more components</div>`;
        }
        const compSection = comps.length > 0
            ? `<div class="league-card-components">${compRows}</div>`
            : '';

        const card = document.createElement('div');
        card.className = 'league-card';
        card.innerHTML = `
            <div class="league-card-header">
                <div class="league-avatar">&#127942;</div>
                <span class="league-card-name">${escapeHtml(league.name)}</span>
                ${league.is_active
                    ? '<span class="badge badge-success" style="font-size:11px;">Active</span>'
                    : '<span class="badge badge-info" style="font-size:11px;">Inactive</span>'}
            </div>
            ${league.description ? `<div class="league-card-desc">${escapeHtml(league.description)}</div>` : ''}
            <div class="league-card-stats">
                <div class="league-stat">
                    <span class="league-stat-value">${comps.length}</span>
                    <span class="league-stat-label">Components</span>
                </div>
                <div class="league-stat">
                    <span class="league-stat-value">${reqCount}</span>
                    <span class="league-stat-label">Required</span>
                </div>
                <div class="league-stat">
                    <span class="league-stat-value">${typeSet.size}</span>
                    <span class="league-stat-label">Types</span>
                </div>
            </div>
            ${compSection}
            <div class="league-card-actions">
                <button class="btn btn-primary btn-sm" onclick="runLeagueCompliance('${escapeAttr(league.id)}', '${escapeAttr(league.name)}', this)">
                    Check My Compliance
                </button>
            </div>
            <div class="compliance-result hidden" id="compliance-${escapeAttr(league.id)}"></div>
        `;
        list.appendChild(card);
    }
}

async function runLeagueCompliance(leagueId, leagueName, btn) {
    const resultDiv = document.getElementById(`compliance-${leagueId}`);
    if (!resultDiv) return;

    btn.disabled = true;
    btn.textContent = 'Checking…';
    resultDiv.innerHTML = '<div class="compliance-summary"><div class="upload-spinner" style="width:14px;height:14px;"></div> Scanning local mods…</div>';
    resultDiv.classList.remove('hidden');

    try {
        const resp = await fetch(`${API}/api/supabase/league/compliance?id=${encodeURIComponent(leagueId)}`);
        const data = await resp.json();
        if (data.error) throw new Error(data.error);

        const comps = data.components || [];
        const allGood = data.all_good;
        const missingCount = comps.filter(c => c.status === 'missing').length;
        const outdatedCount = comps.filter(c => c.status === 'outdated').length;

        let summaryColor = allGood ? 'var(--success)' : 'var(--error)';
        let summaryText = allGood
            ? '&#10003; All required mods installed'
            : `${missingCount > 0 ? missingCount + ' missing' : ''}${missingCount > 0 && outdatedCount > 0 ? ', ' : ''}${outdatedCount > 0 ? outdatedCount + ' outdated' : ''}`;

        let rows = '';
        for (const c of comps) {
            const dot = `<span class="compliance-dot ${c.status}"></span>`;
            const statusLabel = { installed: '✓ Installed', missing: '✗ Missing', outdated: '⚠ Outdated' }[c.status] || c.status;
            rows += `
                <div class="compliance-row">
                    ${dot}
                    <span class="mod-icon ${c.type}" style="width:18px;height:18px;font-size:8px;flex-shrink:0;">${typeIcon(c.type)}</span>
                    <span class="compliance-name" title="${escapeHtml(c.name)}">${escapeHtml(c.name)}</span>
                    <span class="compliance-status" style="color:${c.status === 'installed' ? 'var(--success)' : c.status === 'missing' ? 'var(--error)' : 'var(--warning)'};">${statusLabel}</span>
                </div>`;
        }

        resultDiv.innerHTML = `
            <div class="compliance-summary" style="color:${summaryColor};">${summaryText}</div>
            ${rows}
        `;
    } catch (err) {
        resultDiv.innerHTML = `<div class="compliance-summary" style="color:var(--error);">Error: ${escapeHtml(err.message)}</div>`;
    } finally {
        btn.disabled = false;
        btn.textContent = 'Check My Compliance';
    }
}

function renderPlatformPackages(packages, filter) {
    const list = document.getElementById('platform-packages-list');
    const countBadge = document.getElementById('platform-package-count');

    const filtered = filter
        ? packages.filter(p =>
            p.name.toLowerCase().includes(filter) ||
            (p.description || '').toLowerCase().includes(filter) ||
            (p.category || '').toLowerCase().includes(filter) ||
            (p.tags || []).some(t => t.toLowerCase().includes(filter))
          )
        : packages;

    countBadge.textContent = filtered.length + ' mod' + (filtered.length !== 1 ? 's' : '');

    if (filtered.length === 0) {
        list.innerHTML = `<p class="placeholder">${filter ? 'No mods match your search.' : 'No mods in Supabase yet. Install a mod via the Install Mods tab to sync it.'}</p>`;
        return;
    }

    // Sort: alphabetical by name
    const sorted = [...filtered].sort((a, b) => a.name.localeCompare(b.name));

    list.innerHTML = '';
    for (const pkg of sorted) {
        const comps = pkg.components || [];
        const catIcon = pkgCategoryIcon(pkg.category);
        const catClass = pkgCategoryClass(pkg.category);

        // Components rows — show local install status per component
        let compRows = '';
        for (const c of comps) {
            const hashShort = c.hash ? c.hash.slice(0, 14) + '…' : '';
            const statusDot = `<span class="compliance-dot ${c.local_status || 'missing'}" title="${c.local_status || 'missing'}"></span>`;
            const localInfo = c.local_status === 'installed' && c.local_path
                ? `<span style="font-size:10px;color:var(--text-muted);font-family:'Consolas',monospace;margin-left:4px;">${escapeHtml(c.local_path)}</span>`
                : '';
            compRows += `
                <div class="pkg-component-row">
                    ${statusDot}
                    <span class="mod-icon ${c.type}">${typeIcon(c.type)}</span>
                    <div class="pkg-component-info">
                        <div class="pkg-component-name">${escapeHtml(c.name)}${localInfo}</div>
                        <div class="pkg-component-path">${escapeHtml(c.install_path || '')}</div>
                    </div>
                    <span class="pkg-component-hash" title="${escapeHtml(c.hash || '')}">${hashShort}</span>
                </div>`;
        }

        const tagsHtml = (pkg.tags || []).length > 0
            ? `<div class="pkg-tags">${pkg.tags.map(t => `<span class="pkg-tag">${escapeHtml(t)}</span>`).join('')}</div>`
            : '';

        // Overall installed badge
        const publishBadge = pkg.is_published
            ? ''
            : '<span class="badge badge-warning" style="font-size:11px;">Unpublished</span>';
        const installedBadge = pkg.local_installed
            ? '<span class="badge badge-success" style="font-size:11px;">&#10003; Installed</span>'
            : (comps.length > 0
                ? '<span class="badge badge-error" style="font-size:11px;">Not Installed</span>'
                : '<span class="badge badge-info" style="font-size:11px;">Synced</span>');

        const card = document.createElement('div');
        card.className = 'pkg-card';
        card.innerHTML = `
            <div class="pkg-card-header">
                <div class="pkg-card-icon ${catClass}">${catIcon}</div>
                <div class="pkg-card-info">
                    <div class="pkg-card-name">${escapeHtml(pkg.name)}</div>
                    <div class="pkg-card-meta">
                        <span>${escapeHtml(pkg.category)}</span>
                        ${pkg.version ? `<span>v${escapeHtml(pkg.version)}</span>` : ''}
                        <span>${comps.length} component${comps.length !== 1 ? 's' : ''}</span>
                        ${pkg.download_url ? `<a href="${escapeAttr(pkg.download_url)}" target="_blank" rel="noopener" style="color:var(--accent);text-decoration:none;">&#8599; Download</a>` : ''}
                    </div>
                </div>
                <div class="pkg-card-right">
                    ${publishBadge}${installedBadge}
                    <span class="pkg-expand-icon">&#9660;</span>
                </div>
            </div>
            <div class="pkg-card-body">
                ${pkg.description ? `<div class="pkg-desc">${escapeHtml(pkg.description)}</div>` : ''}
                ${tagsHtml}
                ${comps.length > 0
                    ? `<div class="pkg-components-title">Components (${comps.length})</div>${compRows}`
                    : '<p style="font-size:12px;color:var(--text-muted);">No components indexed yet.</p>'}
                <div class="pkg-hash-row">
                    <span>Package hash:</span>
                    <code title="${escapeHtml(pkg.exe_hash || '')}">${escapeHtml(pkg.exe_hash || '—')}</code>
                </div>
            </div>
        `;
        // Toggle expand on header click
        card.querySelector('.pkg-card-header').addEventListener('click', () => {
            card.classList.toggle('expanded');
        });
        list.appendChild(card);
    }
}

function pkgCategoryIcon(cat) {
    const map = {
        track: 'TK', kart_class: 'KC', engine: 'EN', tyre: 'TY',
        chassis: 'CH', helmet: 'HM', intake: 'IN', template: 'TP',
        multi: '◈', other: '??'
    };
    return map[cat] || '??';
}

function pkgCategoryClass(cat) {
    const map = {
        track: 'tracks', kart_class: 'karts', engine: 'engines', tyre: 'tyres',
        chassis: 'chassis', helmet: 'helmets', intake: 'intakes', template: 'templates',
        multi: 'other', other: 'other'
    };
    return map[cat] || 'other';
}

// --- Utilities ---
const TYPE_ORDER = ['tracks', 'karts', 'chassis', 'engines', 'intakes', 'tyres', 'helmets', 'templates', 'other'];
const TYPE_LABELS = {
    tracks: 'Tracks', karts: 'Karts', chassis: 'Chassis', engines: 'Engines',
    intakes: 'Intakes', tyres: 'Tyres', helmets: 'Helmets', templates: 'Templates', other: 'Other'
};

function typeIcon(type) {
    const icons = {
        tracks: 'TK', track: 'TK',
        karts: 'KT', kart: 'KT',
        chassis: 'CH',
        engines: 'EN', engine: 'EN',
        intakes: 'IN', intake: 'IN',
        tyres: 'TY', tyre: 'TY',
        helmets: 'HM', helmet: 'HM',
        templates: 'TP', template: 'TP',
        bodyworks: 'BW', bodywork: 'BW',
    };
    return icons[type] || '??';
}

function escapeHtml(str) {
    if (!str) return '';
    const div = document.createElement('div');
    div.textContent = str;
    return div.innerHTML;
}

function escapeAttr(str) {
    return str.replace(/'/g, "\\'").replace(/"/g, '&quot;');
}

// --- Debug Tab ---

document.querySelector('[data-tab="debug"]').addEventListener('click', () => {
    loadDebugInfo();
});

document.getElementById('btn-debug-refresh').addEventListener('click', () => {
    loadDebugInfo();
});

async function loadDebugInfo() {
    const container = document.getElementById('debug-content');
    container.innerHTML = '<p class="placeholder">Loading...</p>';

    try {
        const resp = await fetch(`${API}/api/debug/folders`);
        const data = await resp.json();
        renderDebugInfo(data, container);
    } catch (err) {
        container.innerHTML = `<p class="placeholder" style="color:var(--error);">Error: ${escapeHtml(err.message)}</p>`;
    }
}

function renderDebugInfo(data, container) {
    const pathStatusColor = data.path_exists ? 'var(--success)' : 'var(--error)';
    const pathStatusIcon = data.path_exists ? '&#10003;' : '&#10005;';
    const pathStatusLabel = data.path_exists ? 'Found' : 'Not found';

    const sameAsDefault = data.mods_path === data.default_path;

    let catRows = '';
    for (const cat of data.categories) {
        const iconClass = cat.name;
        const statusColor = cat.exists ? 'var(--success)' : 'var(--text-muted)';
        const statusIcon = cat.exists ? '&#10003;' : '&#8212;';
        const statusLabel = cat.exists ? 'Found' : 'Not found';
        const sizeLabel = cat.size_bytes > 0 ? formatBytes(cat.size_bytes) : '';

        let entriesHtml = '';
        if (cat.exists && cat.entries && cat.entries.length > 0) {
            const MAX_SHOW = 20;
            const shown = cat.entries.slice(0, MAX_SHOW);
            entriesHtml = `<div class="debug-entries">` +
                shown.map(e => `<span class="debug-entry ${e.is_dir ? 'is-dir' : ''}" title="${escapeHtml(e.name)}">${escapeHtml(e.name)}</span>`).join('') +
                (cat.entries.length > MAX_SHOW ? `<span class="debug-entry-more">+${cat.entries.length - MAX_SHOW} more</span>` : '') +
                `</div>`;
        }

        catRows += `
            <div class="debug-cat-row">
                <span class="mod-icon ${iconClass}" style="width:28px;height:28px;font-size:11px;flex-shrink:0;">${typeIcon(iconClass)}</span>
                <div class="debug-cat-info">
                    <div class="debug-cat-name">
                        <strong>${escapeHtml(cat.name)}</strong>
                        <span style="color:${statusColor};margin-left:6px;">${statusIcon} ${statusLabel}</span>
                        ${cat.exists ? `<span class="debug-cat-count">${cat.entry_count} item${cat.entry_count !== 1 ? 's' : ''}</span>` : ''}
                        ${sizeLabel ? `<span class="debug-cat-size">${sizeLabel}</span>` : ''}
                    </div>
                    <div class="debug-cat-path" title="${escapeHtml(cat.path)}">${escapeHtml(cat.path)}</div>
                    ${entriesHtml}
                </div>
            </div>`;
    }

    container.innerHTML = `
        <div class="debug-section">
            <div class="debug-row">
                <span class="debug-label">Mods Path</span>
                <span class="debug-value" title="${escapeHtml(data.mods_path)}">${escapeHtml(data.mods_path)}</span>
                <span style="color:${pathStatusColor};margin-left:8px;font-size:12px;">${pathStatusIcon} ${pathStatusLabel}</span>
            </div>
            ${!sameAsDefault ? `
            <div class="debug-row">
                <span class="debug-label">Default Path</span>
                <span class="debug-value" style="color:var(--text-muted);" title="${escapeHtml(data.default_path)}">${escapeHtml(data.default_path)}</span>
                <span class="badge badge-info" style="font-size:10px;margin-left:8px;">Custom</span>
            </div>` : ''}
            <div class="debug-row">
                <span class="debug-label">Mod Store</span>
                <span class="debug-value">${data.stored_mods} stored mod${data.stored_mods !== 1 ? 's' : ''}</span>
            </div>
            <div class="debug-row">
                <span class="debug-label">Pack Groups</span>
                <span class="debug-value">${data.pack_groups} pack group${data.pack_groups !== 1 ? 's' : ''}</span>
            </div>
        </div>
        <div class="debug-section">
            <h3 style="font-size:13px;font-weight:600;color:var(--text-muted);text-transform:uppercase;letter-spacing:0.05em;margin-bottom:12px;">Category Folders</h3>
            <div class="debug-cat-list">${catRows}</div>
        </div>
    `;
}

function formatBytes(bytes) {
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1024 * 1024) return (bytes / 1024).toFixed(1) + ' KB';
    if (bytes < 1024 * 1024 * 1024) return (bytes / (1024 * 1024)).toFixed(1) + ' MB';
    return (bytes / (1024 * 1024 * 1024)).toFixed(2) + ' GB';
}

// ============================================================
// Report Issue Tab
// ============================================================

(function () {
    const discordEl  = document.getElementById('issue-discord');
    const bodyEl     = document.getElementById('issue-body');
    const remaining  = document.getElementById('issue-char-remaining');
    const resultEl   = document.getElementById('issue-result');
    const submitBtn  = document.getElementById('btn-submit-issue');

    bodyEl.addEventListener('input', () => {
        const left = 2000 - bodyEl.value.length;
        remaining.textContent = left;
        remaining.style.color = left < 100 ? 'var(--danger)' : '';
    });

    submitBtn.addEventListener('click', async () => {
        const discord = discordEl.value.trim();
        const issue   = bodyEl.value.trim();

        resultEl.className = 'issue-result hidden';
        resultEl.textContent = '';

        if (!discord) { showIssueResult('err', 'Please enter your Discord handle.'); return; }
        if (!issue)   { showIssueResult('err', 'Please describe the issue.'); return; }

        submitBtn.disabled = true;
        submitBtn.textContent = 'Submitting\u2026';

        try {
            const resp = await fetch(`${API}/api/supabase/report-issue`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ discord, issue }),
            });
            const data = await resp.json();
            if (resp.ok) {
                showIssueResult('ok', '\u2713 Issue submitted \u2014 thanks for the report!');
                discordEl.value = '';
                bodyEl.value = '';
                remaining.textContent = '2000';
            } else {
                showIssueResult('err', data.error || 'Submission failed. Try again.');
            }
        } catch (e) {
            showIssueResult('err', 'Network error: ' + e.message);
        } finally {
            submitBtn.disabled = false;
            submitBtn.textContent = 'Submit Issue';
        }
    });

    function showIssueResult(type, msg) {
        resultEl.className = `issue-result issue-${type}`;
        resultEl.textContent = msg;
    }
})();

// ============================================================
// Welcome / Help Modal
// ============================================================

(function () {
    const STORAGE_KEY = 'krpcm_skip_welcome';
    const modal = document.getElementById('welcome-modal');
    if (!modal) return;

    function closeWelcome() {
        modal.classList.add('hidden');
        if (document.getElementById('welcome-dont-show').checked) {
            localStorage.setItem(STORAGE_KEY, '1');
        }
    }

    document.getElementById('btn-welcome-close').addEventListener('click', closeWelcome);

    const helpBtn = document.getElementById('btn-help');
    if (helpBtn) {
        helpBtn.addEventListener('click', () => {
            document.getElementById('welcome-dont-show').checked = false;
            modal.classList.remove('hidden');
        });
    }

    if (!localStorage.getItem(STORAGE_KEY)) {
        modal.classList.remove('hidden');
    }
})();

// Auto-scan on load
window.addEventListener('DOMContentLoaded', () => {
    scanMods();
});
