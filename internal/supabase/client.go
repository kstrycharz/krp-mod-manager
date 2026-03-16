// Package supabase provides a minimal HTTP client for the Supabase REST API.
// It uses only the Go standard library — no external dependencies.
//
// Security note: only the anon key is used here. It is intentionally public
// (Supabase design) and is safe to bake into the distributed binary.
// Row Level Security on the database is the actual security boundary.
// The service role key (full admin bypass) never enters this file.
package supabase

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is a thin wrapper around the Supabase PostgREST and RPC endpoints.
type Client struct {
	url     string
	anonKey string
	http    *http.Client
}

// NewClient creates a Client. url is your Supabase project URL
// (e.g. "https://xxxx.supabase.co"). anonKey is the public anon key.
// Returns nil if either value is empty so callers can guard with a nil check.
func NewClient(url, anonKey string) *Client {
	url = strings.TrimRight(url, "/")
	if url == "" || anonKey == "" {
		return nil
	}
	return &Client{
		url:     url,
		anonKey: anonKey,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

// Enabled reports whether the client is configured and ready to use.
func (c *Client) Enabled() bool {
	return c != nil && c.url != "" && c.anonKey != ""
}

// Ping performs a lightweight connectivity check against the Supabase REST API.
// It GETs /rest/v1/ which returns the OpenAPI schema — cheap and auth-gated,
// so a 200 means credentials are valid and the project is reachable.
// Returns nil on success, or an error describing what went wrong.
func (c *Client) Ping() error {
	if !c.Enabled() {
		return fmt.Errorf("supabase client is not configured")
	}
	_, _, err := c.do("GET", "/rest/v1/", nil, nil)
	return err
}

// ----------------------------------------------------------------------------
// Core request builder
// ----------------------------------------------------------------------------

func (c *Client) do(method, path string, body interface{}, headers map[string]string) ([]byte, int, error) {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, fmt.Errorf("supabase: marshal body: %w", err)
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, c.url+path, bodyReader)
	if err != nil {
		return nil, 0, fmt.Errorf("supabase: build request: %w", err)
	}

	req.Header.Set("apikey", c.anonKey)
	req.Header.Set("Authorization", "Bearer "+c.anonKey)
	req.Header.Set("Content-Type", "application/json")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("supabase: request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("supabase: read response: %w", err)
	}

	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, fmt.Errorf("supabase: HTTP %d: %s", resp.StatusCode, string(data))
	}

	return data, resp.StatusCode, nil
}

// ----------------------------------------------------------------------------
// PostgREST table operations
// ----------------------------------------------------------------------------

// Insert inserts a single row into table. payload must be a struct or map
// that marshals to a JSON object.
func (c *Client) Insert(table string, payload interface{}) error {
	_, _, err := c.do("POST", "/rest/v1/"+table, payload, map[string]string{
		"Prefer": "return=minimal",
	})
	return err
}

// Upsert inserts or updates a row. onConflict is the column name(s) used to
// detect conflicts (e.g. "exe_hash" or "package_id,hash").
func (c *Client) Upsert(table string, payload interface{}, onConflict string) error {
	path := "/rest/v1/" + table + "?on_conflict=" + onConflict
	_, _, err := c.do("POST", path, payload, map[string]string{
		"Prefer": "return=minimal,resolution=merge-duplicates",
	})
	return err
}

// Select fetches rows from table. filters is a map of column→value for simple
// equality filters (e.g. {"hash": "abc123"}). Returns raw JSON bytes.
func (c *Client) Select(table string, filters map[string]string) ([]byte, error) {
	path := "/rest/v1/" + table + "?select=*"
	for col, val := range filters {
		path += "&" + col + "=eq." + val
	}
	data, _, err := c.do("GET", path, nil, nil)
	return data, err
}

// ----------------------------------------------------------------------------
// RPC (Postgres functions)
// ----------------------------------------------------------------------------

// RPC calls a Postgres function via the /rest/v1/rpc/ endpoint.
// params is marshalled as the function arguments. Returns raw JSON bytes.
func (c *Client) RPC(function string, params interface{}) ([]byte, error) {
	data, _, err := c.do("POST", "/rest/v1/rpc/"+function, params, nil)
	return data, err
}

// ----------------------------------------------------------------------------
// Typed helpers used by the server
// ----------------------------------------------------------------------------

// SyncPackage upserts a mod_packages row. Conflicts are resolved on exe_hash.
func (c *Client) SyncPackage(pkg ModPackageRow) error {
	return c.Upsert("mod_packages", pkg, "exe_hash")
}

// SyncComponent upserts a mod_components row. Conflicts on (package_id, hash).
func (c *Client) SyncComponent(comp ModComponentRow) error {
	return c.Upsert("mod_components", comp, "package_id,hash")
}

// SyncInstallInstruction upserts an install_instructions row.
// Conflicts on (component_id, step_order).
func (c *Client) SyncInstallInstruction(inst InstallInstructionRow) error {
	return c.Upsert("install_instructions", inst, "component_id,step_order")
}

// CheckPackageSubmission calls check_package_submission RPC before inserting
// a new package. Returns a result describing whether the submission is new,
// a duplicate, or a different version of an existing mod.
func (c *Client) CheckPackageSubmission(exeHash, name string) (*PackageSubmissionCheck, error) {
	raw, err := c.RPC("check_package_submission", map[string]string{
		"p_exe_hash": exeHash,
		"p_name":     name,
	})
	if err != nil {
		return nil, err
	}
	var result PackageSubmissionCheck
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("supabase: unmarshal submission check: %w", err)
	}
	return &result, nil
}

// VerifyHash calls the verify_component_hash RPC and returns the result.
func (c *Client) VerifyHash(hash string) (*VerifyHashResult, error) {
	raw, err := c.RPC("verify_component_hash", map[string]string{"p_hash": hash})
	if err != nil {
		return nil, err
	}
	var result VerifyHashResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("supabase: unmarshal verify_hash result: %w", err)
	}
	return &result, nil
}

// GetLeagueManifest calls get_league_pack_manifest RPC and returns raw JSON
// that can be decoded into a modpack.ModPack on the caller side.
func (c *Client) GetLeagueManifest(leagueID string) ([]byte, error) {
	return c.RPC("get_league_pack_manifest", map[string]string{"p_league_id": leagueID})
}

// GetLeagueRequiredHashes calls get_league_required_hashes RPC and returns
// the exact set of component hashes a client must have for a league.
func (c *Client) GetLeagueRequiredHashes(leagueID string) (*LeagueHashManifest, error) {
	raw, err := c.RPC("get_league_required_hashes", map[string]string{"p_league_id": leagueID})
	if err != nil {
		return nil, err
	}
	var result LeagueHashManifest
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("supabase: unmarshal league hashes: %w", err)
	}
	return &result, nil
}

// ReportIssue inserts a row into the issues table.
func (c *Client) ReportIssue(issue IssueRow) error {
	_, _, err := c.do("POST", "/rest/v1/issues", issue, map[string]string{
		"Prefer": "return=minimal",
	})
	return err
}

// UpsertInstallRecord calls upsert_installation_record RPC.
// installedHash may be empty string to signal the component is missing.
func (c *Client) UpsertInstallRecord(machineID, packageID, componentID, installedHash string) error {
	params := map[string]interface{}{
		"p_machine_id":   machineID,
		"p_package_id":   packageID,
		"p_component_id": componentID,
	}
	if installedHash != "" {
		params["p_installed_hash"] = installedHash
	} else {
		params["p_installed_hash"] = nil
	}
	_, err := c.RPC("upsert_installation_record", params)
	return err
}

// ----------------------------------------------------------------------------
// Row types (match database columns 1:1)
// ----------------------------------------------------------------------------

// ModPackageRow maps to the mod_packages table.
type ModPackageRow struct {
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Description  string   `json:"description,omitempty"`
	Category     string   `json:"category"`
	ExeHash      string   `json:"exe_hash"`
	ExeFilename  string   `json:"exe_filename,omitempty"`
	ExeSizeBytes int64    `json:"exe_size_bytes,omitempty"`
	DownloadURL  string   `json:"download_url,omitempty"`
	IsPublished  bool     `json:"is_published"`
	Tags         []string `json:"tags"`
}

// ModComponentRow maps to the mod_components table.
type ModComponentRow struct {
	PackageID   string `json:"package_id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Hash        string `json:"hash"`
	IsRawHash   bool   `json:"is_raw_hash"`
	InstallPath string `json:"install_path"`
}

// InstallInstructionRow maps to the install_instructions table.
type InstallInstructionRow struct {
	ComponentID     string `json:"component_id"`
	StepOrder       int    `json:"step_order"`
	InstructionText string `json:"instruction_text"`
	SourcePath      string `json:"source_path,omitempty"`
	TargetPath      string `json:"target_path,omitempty"`
}

// PackageSubmissionCheck is returned by check_package_submission RPC.
// Status values: "new", "duplicate", "new_version".
type PackageSubmissionCheck struct {
	Status             string `json:"status"`
	Message            string `json:"message"`
	// Set when status = "duplicate"
	PackageID          string `json:"package_id,omitempty"`
	Name               string `json:"name,omitempty"`
	Version            string `json:"version,omitempty"`
	IsPublished        bool   `json:"is_published,omitempty"`
	// Set when status = "new_version"
	ExistingID         string `json:"existing_id,omitempty"`
	ExistingName       string `json:"existing_name,omitempty"`
	ExistingVersion    string `json:"existing_version,omitempty"`
	ExistingHash       string `json:"existing_hash,omitempty"`
	ExistingPublished  bool   `json:"existing_published,omitempty"`
}

// LeagueHashManifest is returned by get_league_required_hashes RPC.
type LeagueHashManifest struct {
	LeagueID   string                   `json:"league_id"`
	LeagueName string                   `json:"league_name"`
	Components []LeagueComponentHash    `json:"components"`
}

// LeagueComponentHash is one component entry in a LeagueHashManifest.
type LeagueComponentHash struct {
	ComponentID     string `json:"component_id"`
	Hash            string `json:"hash"`
	IsRawHash       bool   `json:"is_raw_hash"`
	Type            string `json:"type"`
	Name            string `json:"name"`
	InstallPath     string `json:"install_path"`
	PackageName     string `json:"package_name"`
	PackageVersion  string `json:"package_version"`
	IsRequired      bool   `json:"is_required"`
}

// IssueRow maps to the issues table.
type IssueRow struct {
	SubmittedBy string `json:"submitted_by"`
	Issue       string `json:"issue"`
}

// VerifyHashResult is returned by the verify_component_hash RPC.
type VerifyHashResult struct {
	Found          bool   `json:"found"`
	Hash           string `json:"hash,omitempty"`
	ComponentID    string `json:"component_id,omitempty"`
	ComponentName  string `json:"component_name,omitempty"`
	Type           string `json:"type,omitempty"`
	InstallPath    string `json:"install_path,omitempty"`
	IsRawHash      bool   `json:"is_raw_hash,omitempty"`
	PackageID      string `json:"package_id,omitempty"`
	PackageName    string `json:"package_name,omitempty"`
	PackageVersion string `json:"package_version,omitempty"`
}
