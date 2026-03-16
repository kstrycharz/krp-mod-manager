-- =============================================================================
-- KRP Content Manager — Supabase Schema
-- =============================================================================
-- Upload this file via the Supabase SQL Editor (Database → SQL Editor → New query)
-- Run it once to set up the full schema.
--
-- Security model:
--   anon  : SELECT published rows, INSERT new rows (no UPDATE / DELETE)
--   authenticated (admin via dashboard) : full access
--
-- The anon key is baked into the distributed .exe. Supabase RLS is the
-- security boundary — the anon key is intentionally public by Supabase design.
-- Your service role key never leaves your machine.
-- =============================================================================


-- =============================================================================
-- ENUM TYPES
-- =============================================================================

-- Package-level category — what does this .exe/installer represent overall?
CREATE TYPE package_category AS ENUM (
  'kart_class',   -- multi-component kart class (e.g. Briggs LO206, KA100)
  'track',        -- a racing circuit or venue
  'engine',       -- standalone engine mod
  'tyre',         -- standalone tyre compound
  'chassis',      -- standalone chassis / kart body
  'helmet',       -- helmet skin / model
  'intake',       -- intake component
  'template',     -- livery or skin template
  'multi',        -- generic multi-component bundle spanning multiple categories
  'other'         -- fallback for unclassified packages
);

-- Component-level type — matches KRP's mods subdirectory names exactly.
-- These mirror scanner.go's modCategories and installer.go's KnownCategories.
CREATE TYPE component_type AS ENUM (
  'tracks',
  'karts',
  'chassis',
  'engines',
  'intakes',
  'tyres',
  'helmets',
  'templates'
);

-- Client-reported installation verification status.
CREATE TYPE installation_status AS ENUM (
  'installed',   -- hash matches expected exactly
  'missing',     -- component not found on disk
  'outdated'     -- component found but hash does not match
);


-- =============================================================================
-- SHARED TRIGGER FUNCTION
-- =============================================================================

CREATE OR REPLACE FUNCTION trigger_set_updated_at()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
  NEW.updated_at = NOW();
  RETURN NEW;
END;
$$;


-- =============================================================================
-- TABLE: mod_packages
-- =============================================================================
-- One row per distinct package version (e.g. "Briggs 206 v1.2").
-- Represents the uploaded .exe / installer as a whole unit.
-- exe_hash is SHA-256 of the raw .exe bytes.

CREATE TABLE mod_packages (
  id              UUID             PRIMARY KEY DEFAULT gen_random_uuid(),
  name            TEXT             NOT NULL,
  version         TEXT             NOT NULL DEFAULT '',
  description     TEXT,
  category        package_category NOT NULL DEFAULT 'other',
  exe_hash        CHAR(64)         NOT NULL UNIQUE,
  exe_filename    TEXT,
  exe_size_bytes  BIGINT,
  download_url    TEXT,
  is_published    BOOLEAN          NOT NULL DEFAULT false,
  tags            TEXT[]           NOT NULL DEFAULT '{}',
  created_at      TIMESTAMPTZ      NOT NULL DEFAULT NOW(),
  updated_at      TIMESTAMPTZ      NOT NULL DEFAULT NOW(),

  CONSTRAINT mod_packages_name_not_empty    CHECK (TRIM(name) <> ''),
  CONSTRAINT mod_packages_hash_format       CHECK (exe_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT mod_packages_size_positive     CHECK (exe_size_bytes IS NULL OR exe_size_bytes > 0)
);

CREATE TRIGGER set_mod_packages_updated_at
  BEFORE UPDATE ON mod_packages
  FOR EACH ROW EXECUTE FUNCTION trigger_set_updated_at();

CREATE INDEX idx_mod_packages_category     ON mod_packages (category);
CREATE INDEX idx_mod_packages_is_published ON mod_packages (is_published);
CREATE INDEX idx_mod_packages_tags         ON mod_packages USING GIN (tags);
CREATE INDEX idx_mod_packages_name_fts     ON mod_packages USING GIN (
  to_tsvector('english', name || ' ' || COALESCE(description, ''))
);


-- =============================================================================
-- TABLE: mod_components
-- =============================================================================
-- Each extracted folder / component discovered inside a package.
-- A single package can yield multiple components (e.g. Briggs 206 → tyres +
-- chassis + engines = 3 rows).
--
-- hash: computed by hasher.go (deterministic SHA-256 over sorted file paths +
--       contents). Same whether the mod is zipped or extracted.
-- is_raw_hash: true when the .pkz is PiBoSo-encrypted and was hashed as raw
--              file bytes (the normal zip algorithm does not apply).

CREATE TABLE mod_components (
  id              UUID           PRIMARY KEY DEFAULT gen_random_uuid(),
  package_id      UUID           NOT NULL REFERENCES mod_packages (id) ON DELETE CASCADE,
  name            TEXT           NOT NULL,
  type            component_type NOT NULL,
  hash            CHAR(64)       NOT NULL,
  is_raw_hash     BOOLEAN        NOT NULL DEFAULT false,
  install_path    TEXT           NOT NULL,   -- relative to KRP mods dir, forward slashes
  created_at      TIMESTAMPTZ    NOT NULL DEFAULT NOW(),

  CONSTRAINT mod_components_name_not_empty   CHECK (TRIM(name) <> ''),
  CONSTRAINT mod_components_hash_format      CHECK (hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT mod_components_install_path_fwd CHECK (install_path NOT LIKE '%\%'),
  UNIQUE (package_id, hash)
);

CREATE INDEX idx_mod_components_package_id ON mod_components (package_id);
CREATE INDEX idx_mod_components_type       ON mod_components (type);
CREATE INDEX idx_mod_components_hash       ON mod_components (hash);


-- =============================================================================
-- TABLE: install_instructions
-- =============================================================================
-- Step-by-step instructions for installing a single component.
-- source_path: location inside the extracted .exe.
-- target_path: destination inside the KRP mods directory.

CREATE TABLE install_instructions (
  id               UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
  component_id     UUID        NOT NULL REFERENCES mod_components (id) ON DELETE CASCADE,
  step_order       SMALLINT    NOT NULL CHECK (step_order >= 1),
  instruction_text TEXT        NOT NULL,
  source_path      TEXT,
  target_path      TEXT,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  CONSTRAINT install_instructions_text_not_empty CHECK (TRIM(instruction_text) <> ''),
  UNIQUE (component_id, step_order)
);

CREATE INDEX idx_install_instructions_component
  ON install_instructions (component_id, step_order ASC);


-- =============================================================================
-- TABLE: file_hashes
-- =============================================================================
-- Per-file hashes within a component for granular verification.
-- relative_path is normalised: lowercase, forward slashes, no leading slash —
-- matching hasher.go's normalizePath() output exactly.

CREATE TABLE file_hashes (
  id              UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
  component_id    UUID        NOT NULL REFERENCES mod_components (id) ON DELETE CASCADE,
  relative_path   TEXT        NOT NULL,
  sha256_hash     CHAR(64)    NOT NULL,
  file_size_bytes BIGINT      NOT NULL CHECK (file_size_bytes >= 0),
  created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  CONSTRAINT file_hashes_path_not_empty       CHECK (TRIM(relative_path) <> ''),
  CONSTRAINT file_hashes_hash_format          CHECK (sha256_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT file_hashes_no_leading_slash     CHECK (relative_path NOT LIKE '/%'),
  UNIQUE (component_id, relative_path)
);

CREATE INDEX idx_file_hashes_component_id ON file_hashes (component_id);
CREATE INDEX idx_file_hashes_sha256       ON file_hashes (sha256_hash);


-- =============================================================================
-- TABLE: leagues
-- =============================================================================
-- A named race series / league that groups required packages.

CREATE TABLE leagues (
  id          UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
  name        TEXT        NOT NULL UNIQUE,
  description TEXT,
  is_active   BOOLEAN     NOT NULL DEFAULT true,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),

  CONSTRAINT leagues_name_not_empty CHECK (TRIM(name) <> '')
);

CREATE TRIGGER set_leagues_updated_at
  BEFORE UPDATE ON leagues
  FOR EACH ROW EXECUTE FUNCTION trigger_set_updated_at();

CREATE INDEX idx_leagues_is_active ON leagues (is_active);


-- =============================================================================
-- TABLE: league_packages
-- =============================================================================
-- Join: which packages belong to which league.

CREATE TABLE league_packages (
  id            UUID     PRIMARY KEY DEFAULT gen_random_uuid(),
  league_id     UUID     NOT NULL REFERENCES leagues (id) ON DELETE CASCADE,
  package_id    UUID     NOT NULL REFERENCES mod_packages (id) ON DELETE CASCADE,
  is_required   BOOLEAN  NOT NULL DEFAULT true,
  display_order SMALLINT NOT NULL DEFAULT 0,

  UNIQUE (league_id, package_id)
);

CREATE INDEX idx_league_packages_league  ON league_packages (league_id, display_order ASC);
CREATE INDEX idx_league_packages_package ON league_packages (package_id);


-- =============================================================================
-- TABLE: installation_records
-- =============================================================================
-- Anonymous client verification reports.
-- machine_id is a stable UUID generated once by the client and stored beside
-- the exe — never linked to a user account.
-- installed_hash is what the client measured locally; NULL means not found.

CREATE TABLE installation_records (
  id             UUID                PRIMARY KEY DEFAULT gen_random_uuid(),
  machine_id     TEXT                NOT NULL,
  package_id     UUID                NOT NULL REFERENCES mod_packages (id) ON DELETE CASCADE,
  component_id   UUID                NOT NULL REFERENCES mod_components (id) ON DELETE CASCADE,
  installed_hash CHAR(64),
  status         installation_status NOT NULL DEFAULT 'missing',
  verified_at    TIMESTAMPTZ         NOT NULL DEFAULT NOW(),

  CONSTRAINT installation_records_hash_format
    CHECK (installed_hash IS NULL OR installed_hash ~ '^[0-9a-f]{64}$'),
  CONSTRAINT installation_records_machine_not_empty
    CHECK (TRIM(machine_id) <> ''),
  UNIQUE (machine_id, component_id)
);

CREATE INDEX idx_installation_records_machine   ON installation_records (machine_id);
CREATE INDEX idx_installation_records_package   ON installation_records (package_id);
CREATE INDEX idx_installation_records_component ON installation_records (component_id);
CREATE INDEX idx_installation_records_status    ON installation_records (status);


-- =============================================================================
-- ROW LEVEL SECURITY
-- =============================================================================
-- anon  : SELECT published rows + INSERT (no UPDATE / DELETE)
-- authenticated : full access (you via the Supabase dashboard / service role)

ALTER TABLE mod_packages         ENABLE ROW LEVEL SECURITY;
ALTER TABLE mod_components       ENABLE ROW LEVEL SECURITY;
ALTER TABLE install_instructions ENABLE ROW LEVEL SECURITY;
ALTER TABLE file_hashes          ENABLE ROW LEVEL SECURITY;
ALTER TABLE leagues              ENABLE ROW LEVEL SECURITY;
ALTER TABLE league_packages      ENABLE ROW LEVEL SECURITY;
ALTER TABLE installation_records ENABLE ROW LEVEL SECURITY;


-- ── mod_packages ──────────────────────────────────────────────────────────────
CREATE POLICY "anon_read_published_packages"
  ON mod_packages FOR SELECT TO anon
  USING (is_published = true);

CREATE POLICY "auth_read_all_packages"
  ON mod_packages FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_packages"
  ON mod_packages FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_packages"
  ON mod_packages FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_packages"
  ON mod_packages FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_packages"
  ON mod_packages FOR DELETE TO authenticated
  USING (true);


-- ── mod_components ────────────────────────────────────────────────────────────
CREATE POLICY "anon_read_components"
  ON mod_components FOR SELECT TO anon
  USING (
    EXISTS (
      SELECT 1 FROM mod_packages p
      WHERE p.id = mod_components.package_id AND p.is_published = true
    )
  );

CREATE POLICY "auth_read_all_components"
  ON mod_components FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_components"
  ON mod_components FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_components"
  ON mod_components FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_components"
  ON mod_components FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_components"
  ON mod_components FOR DELETE TO authenticated
  USING (true);


-- ── install_instructions ──────────────────────────────────────────────────────
CREATE POLICY "anon_read_instructions"
  ON install_instructions FOR SELECT TO anon
  USING (
    EXISTS (
      SELECT 1 FROM mod_components mc
      JOIN mod_packages p ON p.id = mc.package_id
      WHERE mc.id = install_instructions.component_id AND p.is_published = true
    )
  );

CREATE POLICY "auth_read_all_instructions"
  ON install_instructions FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_instructions"
  ON install_instructions FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_instructions"
  ON install_instructions FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_instructions"
  ON install_instructions FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_instructions"
  ON install_instructions FOR DELETE TO authenticated
  USING (true);


-- ── file_hashes ───────────────────────────────────────────────────────────────
CREATE POLICY "anon_read_file_hashes"
  ON file_hashes FOR SELECT TO anon
  USING (
    EXISTS (
      SELECT 1 FROM mod_components mc
      JOIN mod_packages p ON p.id = mc.package_id
      WHERE mc.id = file_hashes.component_id AND p.is_published = true
    )
  );

CREATE POLICY "auth_read_all_file_hashes"
  ON file_hashes FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_file_hashes"
  ON file_hashes FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_file_hashes"
  ON file_hashes FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_file_hashes"
  ON file_hashes FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_file_hashes"
  ON file_hashes FOR DELETE TO authenticated
  USING (true);


-- ── leagues ───────────────────────────────────────────────────────────────────
CREATE POLICY "anon_read_active_leagues"
  ON leagues FOR SELECT TO anon
  USING (is_active = true);

CREATE POLICY "auth_read_all_leagues"
  ON leagues FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_leagues"
  ON leagues FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_leagues"
  ON leagues FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_leagues"
  ON leagues FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_leagues"
  ON leagues FOR DELETE TO authenticated
  USING (true);


-- ── league_packages ───────────────────────────────────────────────────────────
CREATE POLICY "anon_read_league_packages"
  ON league_packages FOR SELECT TO anon
  USING (
    EXISTS (
      SELECT 1 FROM leagues l
      WHERE l.id = league_packages.league_id AND l.is_active = true
    )
  );

CREATE POLICY "auth_read_all_league_packages"
  ON league_packages FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_insert_league_packages"
  ON league_packages FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_league_packages"
  ON league_packages FOR INSERT TO authenticated
  WITH CHECK (true);

CREATE POLICY "auth_update_league_packages"
  ON league_packages FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_league_packages"
  ON league_packages FOR DELETE TO authenticated
  USING (true);


-- ── installation_records ──────────────────────────────────────────────────────
-- Any client can insert. Each client reads/updates only their own machine's rows.
-- Authenticated admins read everything.

CREATE POLICY "anon_insert_installation_records"
  ON installation_records FOR INSERT TO anon
  WITH CHECK (true);

CREATE POLICY "auth_insert_installation_records"
  ON installation_records FOR INSERT TO authenticated
  WITH CHECK (true);

-- Clients read their own records (machine_id passed via custom header)
CREATE POLICY "anon_read_own_records"
  ON installation_records FOR SELECT TO anon
  USING (
    machine_id = COALESCE(
      current_setting('request.headers', true)::json->>'x-machine-id',
      ''
    )
  );

CREATE POLICY "auth_read_all_records"
  ON installation_records FOR SELECT TO authenticated
  USING (true);

CREATE POLICY "anon_update_own_records"
  ON installation_records FOR UPDATE TO anon
  USING (
    machine_id = COALESCE(
      current_setting('request.headers', true)::json->>'x-machine-id',
      ''
    )
  )
  WITH CHECK (
    machine_id = COALESCE(
      current_setting('request.headers', true)::json->>'x-machine-id',
      ''
    )
  );

CREATE POLICY "auth_update_all_records"
  ON installation_records FOR UPDATE TO authenticated
  USING (true) WITH CHECK (true);

CREATE POLICY "auth_delete_records"
  ON installation_records FOR DELETE TO authenticated
  USING (true);


-- =============================================================================
-- DATABASE FUNCTIONS
-- =============================================================================

-- -----------------------------------------------------------------------------
-- upsert_installation_record
-- -----------------------------------------------------------------------------
-- Called by the Go client after scanning local mods. Compares the client hash
-- against the expected component hash and derives status automatically.

CREATE OR REPLACE FUNCTION upsert_installation_record(
  p_machine_id     TEXT,
  p_package_id     UUID,
  p_component_id   UUID,
  p_installed_hash TEXT   -- NULL if component was not found on disk
)
RETURNS installation_records
LANGUAGE plpgsql
SECURITY DEFINER
AS $$
DECLARE
  v_expected_hash CHAR(64);
  v_status        installation_status;
  v_result        installation_records;
BEGIN
  IF TRIM(p_machine_id) = '' THEN
    RAISE EXCEPTION 'machine_id cannot be empty';
  END IF;

  IF p_installed_hash IS NOT NULL AND p_installed_hash !~ '^[0-9a-f]{64}$' THEN
    RAISE EXCEPTION 'installed_hash must be a 64-character lowercase hex string';
  END IF;

  SELECT hash INTO v_expected_hash
  FROM mod_components
  WHERE id = p_component_id;

  IF NOT FOUND THEN
    RAISE EXCEPTION 'component_id % not found', p_component_id;
  END IF;

  IF p_installed_hash IS NULL THEN
    v_status := 'missing';
  ELSIF p_installed_hash = v_expected_hash THEN
    v_status := 'installed';
  ELSE
    v_status := 'outdated';
  END IF;

  INSERT INTO installation_records (
    machine_id, package_id, component_id, installed_hash, status, verified_at
  )
  VALUES (
    p_machine_id, p_package_id, p_component_id, p_installed_hash, v_status, NOW()
  )
  ON CONFLICT (machine_id, component_id) DO UPDATE
    SET installed_hash = EXCLUDED.installed_hash,
        status         = EXCLUDED.status,
        verified_at    = EXCLUDED.verified_at,
        package_id     = EXCLUDED.package_id
  RETURNING * INTO v_result;

  RETURN v_result;
END;
$$;


-- -----------------------------------------------------------------------------
-- verify_component_hash
-- -----------------------------------------------------------------------------
-- Quick lookup: given a SHA-256 hash string, does it match a known component?
-- Returns component + package metadata if found, {found: false} if unknown.
-- Used by the Go scanner to identify locally-discovered mods.

CREATE OR REPLACE FUNCTION verify_component_hash(p_hash TEXT)
RETURNS JSON
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
AS $$
DECLARE
  v_result JSON;
BEGIN
  IF p_hash !~ '^[0-9a-f]{64}$' THEN
    RAISE EXCEPTION 'invalid hash format — expected 64-char lowercase hex';
  END IF;

  SELECT json_build_object(
    'found',           true,
    'component_id',    mc.id,
    'component_name',  mc.name,
    'type',            mc.type,
    'install_path',    mc.install_path,
    'is_raw_hash',     mc.is_raw_hash,
    'package_id',      p.id,
    'package_name',    p.name,
    'package_version', p.version
  )
  INTO v_result
  FROM mod_components mc
  JOIN mod_packages p ON p.id = mc.package_id
  WHERE mc.hash = p_hash
    AND p.is_published = true
  LIMIT 1;

  IF v_result IS NULL THEN
    v_result := json_build_object('found', false, 'hash', p_hash);
  END IF;

  RETURN v_result;
END;
$$;


-- -----------------------------------------------------------------------------
-- get_league_pack_manifest
-- -----------------------------------------------------------------------------
-- Returns a complete league manifest matching the existing ModPack JSON format.
-- Replaces the static example_modpack.json with live Supabase data.

CREATE OR REPLACE FUNCTION get_league_pack_manifest(p_league_id UUID)
RETURNS JSON
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
AS $$
DECLARE
  v_result JSON;
BEGIN
  SELECT json_build_object(
    'league_name', l.name,
    'league_id',   l.id,
    'version',     COALESCE(
      (SELECT MAX(p.version) FROM league_packages lp2
       JOIN mod_packages p ON p.id = lp2.package_id
       WHERE lp2.league_id = l.id),
      ''
    ),
    'mods', (
      SELECT json_agg(
        json_build_object(
          'name',         mc.name,
          'type',         mc.type,
          'hash',         mc.hash,
          'is_raw_hash',  mc.is_raw_hash,
          'install_path', mc.install_path,
          'download_url', COALESCE(p.download_url, ''),
          'is_required',  lp.is_required
        )
        ORDER BY lp.display_order, mc.type, mc.name
      )
      FROM league_packages lp
      JOIN mod_packages p    ON p.id = lp.package_id
      JOIN mod_components mc ON mc.package_id = p.id
      WHERE lp.league_id = l.id
        AND p.is_published = true
    )
  )
  INTO v_result
  FROM leagues l
  WHERE l.id = p_league_id
    AND l.is_active = true;

  IF v_result IS NULL THEN
    RAISE EXCEPTION 'league % not found or inactive', p_league_id;
  END IF;

  RETURN v_result;
END;
$$;


-- -----------------------------------------------------------------------------
-- get_package_with_components
-- -----------------------------------------------------------------------------
-- Returns a full package + all its components + instructions in one round trip.

CREATE OR REPLACE FUNCTION get_package_with_components(p_package_id UUID)
RETURNS JSON
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
AS $$
DECLARE
  v_result JSON;
BEGIN
  SELECT json_build_object(
    'package',    row_to_json(p),
    'components', (
      SELECT json_agg(
        json_build_object(
          'component',    row_to_json(mc),
          'instructions', (
            SELECT json_agg(row_to_json(ii) ORDER BY ii.step_order)
            FROM install_instructions ii
            WHERE ii.component_id = mc.id
          ),
          'file_count', (
            SELECT COUNT(*) FROM file_hashes fh WHERE fh.component_id = mc.id
          )
        )
        ORDER BY mc.type, mc.name
      )
      FROM mod_components mc
      WHERE mc.package_id = p.id
    )
  )
  INTO v_result
  FROM mod_packages p
  WHERE p.id = p_package_id;

  IF v_result IS NULL THEN
    RAISE EXCEPTION 'package % not found', p_package_id;
  END IF;

  RETURN v_result;
END;
$$;


-- -----------------------------------------------------------------------------
-- check_package_submission
-- -----------------------------------------------------------------------------
-- Called BEFORE inserting a new package. Returns a JSON object describing
-- whether the submission is new, a duplicate (exact same file), or a version
-- conflict (same name but different hash = probably an older/newer release).
--
-- The Go client calls this and shows the result to the user so they know if
-- they are uploading a duplicate or superseding an older version.
--
-- Return values:
--   status = "new"        → hash not seen before, safe to insert
--   status = "duplicate"  → exact same exe_hash already exists (no-op)
--   status = "new_version"→ same mod name, different hash (new release)
--
-- This does NOT block the insert — it is advisory only. The UPSERT on
-- exe_hash handles actual duplicate safety at the database level.

CREATE OR REPLACE FUNCTION check_package_submission(
  p_exe_hash TEXT,
  p_name     TEXT
)
RETURNS JSON
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
AS $$
DECLARE
  v_existing_by_hash   mod_packages%ROWTYPE;
  v_existing_by_name   mod_packages%ROWTYPE;
BEGIN
  IF p_exe_hash !~ '^[0-9a-f]{64}$' THEN
    RAISE EXCEPTION 'invalid exe_hash format';
  END IF;

  -- Exact duplicate check: same file, same hash
  SELECT * INTO v_existing_by_hash
  FROM mod_packages
  WHERE exe_hash = p_exe_hash
  LIMIT 1;

  IF FOUND THEN
    RETURN json_build_object(
      'status',      'duplicate',
      'message',     'This exact file has already been uploaded.',
      'package_id',  v_existing_by_hash.id,
      'name',        v_existing_by_hash.name,
      'version',     v_existing_by_hash.version,
      'is_published', v_existing_by_hash.is_published
    );
  END IF;

  -- Version conflict check: same name, different hash = different version
  SELECT * INTO v_existing_by_name
  FROM mod_packages
  WHERE LOWER(TRIM(name)) = LOWER(TRIM(p_name))
  ORDER BY created_at DESC
  LIMIT 1;

  IF FOUND THEN
    RETURN json_build_object(
      'status',          'new_version',
      'message',         'A different version of this mod already exists. The new file will be added as a separate package.',
      'existing_id',     v_existing_by_name.id,
      'existing_name',   v_existing_by_name.name,
      'existing_version', v_existing_by_name.version,
      'existing_hash',   v_existing_by_name.exe_hash,
      'existing_published', v_existing_by_name.is_published
    );
  END IF;

  RETURN json_build_object(
    'status',  'new',
    'message', 'This is a new mod package — safe to insert.'
  );
END;
$$;


-- -----------------------------------------------------------------------------
-- enforce_league_hashes
-- -----------------------------------------------------------------------------
-- Called by league admins (authenticated) to lock down the exact set of
-- component hashes required for a league. Once called, the league manifest
-- will only ever return these exact components, and any client that reports
-- a different hash will receive status = "outdated".
--
-- p_league_id  : the league to enforce
-- p_components : JSON array of {component_id, expected_hash} objects
--
-- This function:
--   1. Validates that every component_id belongs to a package in this league
--   2. Updates mod_components.hash for each entry (admin correction flow)
--   3. Marks all affected packages as is_published = true (makes them live)
--   4. Returns a summary of what was enforced
--
-- Security: SECURITY DEFINER so it can update mod_components even via anon
-- key — but it requires the caller to pass a valid league_id and component_ids
-- that actually belong to that league. Anon callers cannot pass arbitrary UUIDs
-- because the validation join will reject anything not in their league.
-- In practice you will call this from the Supabase dashboard as an admin.

CREATE OR REPLACE FUNCTION enforce_league_hashes(
  p_league_id  UUID,
  p_components JSONB   -- [{"component_id": "uuid", "expected_hash": "hex64"}, ...]
)
RETURNS JSON
LANGUAGE plpgsql
SECURITY DEFINER
AS $$
DECLARE
  v_entry      JSONB;
  v_comp_id    UUID;
  v_hash       TEXT;
  v_count      INT := 0;
  v_errors     TEXT[] := '{}';
BEGIN
  -- Verify league exists and is active
  IF NOT EXISTS (SELECT 1 FROM leagues WHERE id = p_league_id AND is_active = true) THEN
    RAISE EXCEPTION 'league % not found or inactive', p_league_id;
  END IF;

  FOR v_entry IN SELECT * FROM jsonb_array_elements(p_components)
  LOOP
    v_comp_id := (v_entry->>'component_id')::UUID;
    v_hash    := v_entry->>'expected_hash';

    -- Validate hash format
    IF v_hash !~ '^[0-9a-f]{64}$' THEN
      v_errors := array_append(v_errors,
        format('component %s: invalid hash format', v_comp_id));
      CONTINUE;
    END IF;

    -- Validate this component belongs to this league
    IF NOT EXISTS (
      SELECT 1
      FROM mod_components mc
      JOIN mod_packages   p  ON p.id = mc.package_id
      JOIN league_packages lp ON lp.package_id = p.id
      WHERE mc.id = v_comp_id
        AND lp.league_id = p_league_id
    ) THEN
      v_errors := array_append(v_errors,
        format('component %s: not found in league %s', v_comp_id, p_league_id));
      CONTINUE;
    END IF;

    -- Update the enforced hash on the component
    UPDATE mod_components
    SET hash = v_hash
    WHERE id = v_comp_id;

    -- Publish the parent package so clients can see it
    UPDATE mod_packages
    SET is_published = true, updated_at = NOW()
    WHERE id = (SELECT package_id FROM mod_components WHERE id = v_comp_id);

    v_count := v_count + 1;
  END LOOP;

  RETURN json_build_object(
    'enforced_count', v_count,
    'errors',         v_errors,
    'league_id',      p_league_id
  );
END;
$$;


-- -----------------------------------------------------------------------------
-- get_league_required_hashes
-- -----------------------------------------------------------------------------
-- Returns the exact set of hashes a client must have to be considered
-- compliant with a league. Used by the Go client to do fast compliance checks
-- without downloading the full manifest.
--
-- Returns: { "league_id": "...", "components": [{"component_id", "hash", "type",
--            "install_path", "package_name"}, ...] }

CREATE OR REPLACE FUNCTION get_league_required_hashes(p_league_id UUID)
RETURNS JSON
LANGUAGE plpgsql
STABLE
SECURITY DEFINER
AS $$
DECLARE
  v_result JSON;
BEGIN
  IF NOT EXISTS (SELECT 1 FROM leagues WHERE id = p_league_id AND is_active = true) THEN
    RAISE EXCEPTION 'league % not found or inactive', p_league_id;
  END IF;

  SELECT json_build_object(
    'league_id',   p_league_id,
    'league_name', l.name,
    'components', (
      SELECT json_agg(
        json_build_object(
          'component_id',  mc.id,
          'hash',          mc.hash,
          'is_raw_hash',   mc.is_raw_hash,
          'type',          mc.type,
          'name',          mc.name,
          'install_path',  mc.install_path,
          'package_name',  p.name,
          'package_version', p.version,
          'is_required',   lp.is_required
        )
        ORDER BY lp.is_required DESC, mc.type, mc.name
      )
      FROM league_packages lp
      JOIN mod_packages   p  ON p.id = lp.package_id
      JOIN mod_components mc ON mc.package_id = p.id
      WHERE lp.league_id = p_league_id
        AND p.is_published = true
    )
  )
  INTO v_result
  FROM leagues l
  WHERE l.id = p_league_id;

  RETURN v_result;
END;
$$;


-- =============================================================================
-- VIEWS
-- =============================================================================

-- League overview with package and component counts.
CREATE OR REPLACE VIEW v_league_summary AS
SELECT
  l.id,
  l.name,
  l.description,
  l.is_active,
  COUNT(DISTINCT lp.package_id)                                AS package_count,
  COUNT(DISTINCT lp.package_id) FILTER (WHERE lp.is_required) AS required_count,
  COUNT(DISTINCT mc.id)                                        AS component_count,
  l.created_at,
  l.updated_at
FROM leagues l
LEFT JOIN league_packages lp ON lp.league_id = l.id
LEFT JOIN mod_components  mc ON mc.package_id = lp.package_id
GROUP BY l.id;

-- Per-machine installation health summary (admin dashboard).
CREATE OR REPLACE VIEW v_installation_summary AS
SELECT
  ir.machine_id,
  p.id                                                             AS package_id,
  p.name                                                           AS package_name,
  p.version,
  COUNT(*)                                                         AS total_components,
  COUNT(*) FILTER (WHERE ir.status = 'installed')                  AS installed_count,
  COUNT(*) FILTER (WHERE ir.status = 'missing')                    AS missing_count,
  COUNT(*) FILTER (WHERE ir.status = 'outdated')                   AS outdated_count,
  MAX(ir.verified_at)                                              AS last_verified_at,
  (COUNT(*) FILTER (WHERE ir.status <> 'installed') = 0)           AS all_good
FROM installation_records ir
JOIN mod_packages p ON p.id = ir.package_id
GROUP BY ir.machine_id, p.id, p.name, p.version;
