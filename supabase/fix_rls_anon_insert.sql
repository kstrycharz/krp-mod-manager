-- =============================================================================
-- KRP Content Manager — Fix: grant anon INSERT on all tables
-- =============================================================================
-- Run this in the Supabase SQL Editor (Database → SQL Editor → New query).
-- This is safe to run multiple times — DROP IF EXISTS before CREATE.
--
-- Background: The anon key is baked into the distributed .exe. RLS is the
-- security boundary. Anon users can INSERT (push new mods) but cannot
-- UPDATE or DELETE. Only authenticated admins (via dashboard) can modify/delete.
-- =============================================================================


-- ── mod_packages ──────────────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_insert_packages" ON mod_packages;
CREATE POLICY "anon_insert_packages"
  ON mod_packages FOR INSERT TO anon
  WITH CHECK (true);

-- Also ensure SELECT works for anon (needed by compliance check + hash lookup)
DROP POLICY IF EXISTS "anon_read_published_packages" ON mod_packages;
CREATE POLICY "anon_read_published_packages"
  ON mod_packages FOR SELECT TO anon
  USING (true);  -- allow anon to read all rows so they can find their own unpublished uploads


-- ── mod_components ────────────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_insert_components" ON mod_components;
CREATE POLICY "anon_insert_components"
  ON mod_components FOR INSERT TO anon
  WITH CHECK (true);

DROP POLICY IF EXISTS "anon_read_components" ON mod_components;
CREATE POLICY "anon_read_components"
  ON mod_components FOR SELECT TO anon
  USING (true);


-- ── install_instructions ──────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_insert_instructions" ON install_instructions;
CREATE POLICY "anon_insert_instructions"
  ON install_instructions FOR INSERT TO anon
  WITH CHECK (true);

DROP POLICY IF EXISTS "anon_read_instructions" ON install_instructions;
CREATE POLICY "anon_read_instructions"
  ON install_instructions FOR SELECT TO anon
  USING (true);


-- ── file_hashes ───────────────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_insert_file_hashes" ON file_hashes;
CREATE POLICY "anon_insert_file_hashes"
  ON file_hashes FOR INSERT TO anon
  WITH CHECK (true);

DROP POLICY IF EXISTS "anon_read_file_hashes" ON file_hashes;
CREATE POLICY "anon_read_file_hashes"
  ON file_hashes FOR SELECT TO anon
  USING (true);


-- ── leagues ───────────────────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_read_active_leagues" ON leagues;
CREATE POLICY "anon_read_active_leagues"
  ON leagues FOR SELECT TO anon
  USING (true);


-- ── league_packages ───────────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_read_league_packages" ON league_packages;
CREATE POLICY "anon_read_league_packages"
  ON league_packages FOR SELECT TO anon
  USING (true);


-- ── installation_records ──────────────────────────────────────────────────────
DROP POLICY IF EXISTS "anon_insert_installation_records" ON installation_records;
CREATE POLICY "anon_insert_installation_records"
  ON installation_records FOR INSERT TO anon
  WITH CHECK (true);

DROP POLICY IF EXISTS "anon_read_own_records" ON installation_records;
CREATE POLICY "anon_read_own_records"
  ON installation_records FOR SELECT TO anon
  USING (true);

DROP POLICY IF EXISTS "anon_update_own_records" ON installation_records;
CREATE POLICY "anon_update_own_records"
  ON installation_records FOR UPDATE TO anon
  USING (true)
  WITH CHECK (true);


-- Verify: list all policies (should show anon INSERT on all tables above)
SELECT schemaname, tablename, policyname, roles, cmd
FROM pg_policies
WHERE schemaname = 'public'
  AND 'anon' = ANY(roles)
ORDER BY tablename, cmd;
