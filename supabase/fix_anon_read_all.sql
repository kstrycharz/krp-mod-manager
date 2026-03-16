-- =============================================================================
-- Fix: Allow anon to read ALL mod_packages and mod_components
-- =============================================================================
-- The original RLS policies restricted anon SELECT to published packages only.
-- This prevented the Platform tab from showing newly uploaded (unpublished) mods.
-- The anon key is intentionally public and the data is non-sensitive, so allowing
-- anon to read all packages is safe.
--
-- Also updates verify_component_hash to search all packages (not just published).
--
-- Run this in Supabase SQL Editor after the initial schema.sql setup.
-- =============================================================================

-- Drop the old restrictive policies
DROP POLICY IF EXISTS "anon_read_published_packages" ON mod_packages;
DROP POLICY IF EXISTS "anon_read_components" ON mod_components;

-- Allow anon to read ALL packages (not just published)
CREATE POLICY "anon_read_all_packages"
  ON mod_packages FOR SELECT TO anon
  USING (true);

-- Allow anon to read ALL components (not just those under published packages)
CREATE POLICY "anon_read_all_components"
  ON mod_components FOR SELECT TO anon
  USING (true);


-- =============================================================================
-- Fix: verify_component_hash should search ALL packages (not just published)
-- =============================================================================
-- The original function only returned matches from published packages, meaning
-- newly uploaded mods would never be found by hash lookup.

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
  LIMIT 1;

  IF v_result IS NULL THEN
    v_result := json_build_object('found', false, 'hash', p_hash);
  END IF;

  RETURN v_result;
END;
$$;
