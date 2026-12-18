// Package modrinth discovers compatible Fabric mods and resolves install manifests.
package modrinth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const apiURL = "https://api.modrinth.com/v2"

// fabricAPIProjectID is Modrinth's Fabric API. Fabric mods load only with it, but many
// mods omit it from Modrinth dependencies, so Resolve adds it explicitly.
const fabricAPIProjectID = "P7dR8mSH"

var (
	identifier    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	sha1Pattern   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha512Pattern = regexp.MustCompile(`^[0-9a-f]{128}$`)
)

// Client accesses the official Modrinth API. Set Transport before use to override
// the HTTP transport. A nil Transport uses http.DefaultTransport.
type Client struct {
	Transport http.RoundTripper
}

func New() *Client { return &Client{} }

type Project struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	IconURL     string `json:"iconUrl"`
	ServerSide  string `json:"serverSide"`
}

type Version struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"projectId"`
	Name          string    `json:"name"`
	VersionNumber string    `json:"versionNumber"`
	VersionType   string    `json:"versionType"`
	DatePublished time.Time `json:"datePublished"`
	GameVersions  []string  `json:"gameVersions"`
	Loaders       []string  `json:"loaders"`
}

// Mod is one resolved, installable file from the Modrinth CDN.
type Mod struct {
	ProjectID     string `json:"projectId"`
	VersionID     string `json:"versionId"`
	Title         string `json:"title"`
	VersionNumber string `json:"versionNumber"`
	Filename      string `json:"filename"`
	URL           string `json:"url"`
	SHA512        string `json:"sha512"`
	SHA1          string `json:"sha1"`
}

type apiProject struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	IconURL     string `json:"icon_url"`
	ServerSide  string `json:"server_side"`
	ProjectType string `json:"project_type"`
}

func (p apiProject) project(id string) Project {
	return Project{ID: id, Slug: p.Slug, Title: p.Title, Description: p.Description, IconURL: p.IconURL, ServerSide: p.ServerSide}
}

func (p apiProject) supportsServer() bool {
	return p.ServerSide == "required" || p.ServerSide == "optional"
}

type dependency struct {
	VersionID      string `json:"version_id"`
	ProjectID      string `json:"project_id"`
	DependencyType string `json:"dependency_type"`
}

type file struct {
	Filename string            `json:"filename"`
	URL      string            `json:"url"`
	Primary  bool              `json:"primary"`
	Hashes   map[string]string `json:"hashes"`
}

type apiVersion struct {
	ID            string       `json:"id"`
	ProjectID     string       `json:"project_id"`
	Name          string       `json:"name"`
	VersionNumber string       `json:"version_number"`
	VersionType   string       `json:"version_type"`
	DatePublished time.Time    `json:"date_published"`
	GameVersions  []string     `json:"game_versions"`
	Loaders       []string     `json:"loaders"`
	Dependencies  []dependency `json:"dependencies"`
	Files         []file       `json:"files"`
}

func (v apiVersion) compatible(gameVersion string) bool {
	return slices.Contains(v.Loaders, "fabric") && slices.Contains(v.GameVersions, gameVersion)
}

func (c *Client) Search(ctx context.Context, query, gameVersion string) ([]Project, error) {
	if gameVersion == "" {
		return nil, errors.New("Minecraft version is required")
	}
	facets, err := json.Marshal([][]string{
		{"project_type:mod"}, {"categories:fabric"}, {"versions:" + gameVersion},
		{"server_side:required", "server_side:optional"},
	})
	if err != nil {
		return nil, err
	}
	var response struct {
		Hits []apiProject `json:"hits"`
	}
	params := url.Values{"query": {query}, "facets": {string(facets)}}
	if err := c.get(ctx, "/search", params, &response); err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(response.Hits))
	for _, hit := range response.Hits {
		if identifier.MatchString(hit.ProjectID) && hit.supportsServer() {
			projects = append(projects, hit.project(hit.ProjectID))
		}
	}
	return projects, nil
}

func (c *Client) Versions(ctx context.Context, projectID, gameVersion string) ([]Version, error) {
	versions, err := c.versions(ctx, projectID, gameVersion)
	if err != nil {
		return nil, err
	}
	result := make([]Version, 0, len(versions))
	for _, v := range versions {
		result = append(result, Version{
			ID: v.ID, ProjectID: v.ProjectID, Name: v.Name, VersionNumber: v.VersionNumber,
			VersionType: v.VersionType, DatePublished: v.DatePublished, GameVersions: v.GameVersions, Loaders: v.Loaders,
		})
	}
	return result, nil
}

// Resolve returns the version and its transitive required dependencies, root first,
// with one entry per project. Optional dependencies are not installed. The latest
// compatible Fabric API is always included (after the root) unless already present.
func (c *Client) Resolve(ctx context.Context, versionID, gameVersion string) ([]Mod, error) {
	if !identifier.MatchString(versionID) || gameVersion == "" {
		return nil, errors.New("valid Modrinth version ID and Minecraft version are required")
	}
	var root apiVersion
	if err := c.get(ctx, "/version/"+versionID, nil, &root); err != nil {
		return nil, err
	}
	r := &resolution{client: c, gameVersion: gameVersion, seen: map[string]bool{}, active: map[string]bool{}}
	if err := r.add(ctx, root); err != nil {
		return nil, err
	}
	if !r.seen[fabricAPIProjectID] {
		versions, err := c.versions(ctx, fabricAPIProjectID, gameVersion)
		if err != nil {
			return nil, err
		}
		if len(versions) == 0 {
			return nil, fmt.Errorf("no Fabric API version for Minecraft %s", gameVersion)
		}
		if err := r.add(ctx, versions[0]); err != nil {
			return nil, err
		}
	}
	return r.mods, nil
}

type resolution struct {
	client      *Client
	gameVersion string
	mods        []Mod
	seen        map[string]bool // projects fully resolved
	active      map[string]bool // projects on the current dependency path
}

func (r *resolution) add(ctx context.Context, v apiVersion) error {
	if !identifier.MatchString(v.ID) || !identifier.MatchString(v.ProjectID) || !v.compatible(r.gameVersion) {
		return fmt.Errorf("version %s is not a Fabric build for Minecraft %s", v.ID, r.gameVersion)
	}
	f, err := primaryFile(v.Files)
	if err != nil {
		return fmt.Errorf("version %s: %w", v.ID, err)
	}
	if r.seen[v.ProjectID] {
		return nil
	}
	if r.active[v.ProjectID] {
		return fmt.Errorf("dependency cycle involving project %s", v.ProjectID)
	}
	project, err := r.client.project(ctx, v.ProjectID)
	if err != nil {
		return err
	}
	if project.ProjectType != "mod" || !project.supportsServer() {
		return fmt.Errorf("project %s is not a server-side Fabric mod", v.ProjectID)
	}
	r.active[v.ProjectID] = true
	defer delete(r.active, v.ProjectID)
	index := len(r.mods)
	r.mods = append(r.mods, Mod{})
	for _, dep := range v.Dependencies {
		if dep.DependencyType != "required" {
			continue
		}
		child, err := r.client.dependency(ctx, dep, r.gameVersion)
		if err != nil {
			return err
		}
		if err := r.add(ctx, child); err != nil {
			return err
		}
	}
	r.seen[v.ProjectID] = true
	r.mods[index] = Mod{
		ProjectID: v.ProjectID, VersionID: v.ID, Title: project.Title, VersionNumber: v.VersionNumber,
		Filename: f.Filename, URL: f.URL, SHA1: f.Hashes["sha1"], SHA512: f.Hashes["sha512"],
	}
	return nil
}

func (c *Client) dependency(ctx context.Context, dep dependency, gameVersion string) (apiVersion, error) {
	if dep.VersionID != "" {
		if !identifier.MatchString(dep.VersionID) {
			return apiVersion{}, errors.New("invalid Modrinth dependency version ID")
		}
		var v apiVersion
		if err := c.get(ctx, "/version/"+dep.VersionID, nil, &v); err != nil {
			return apiVersion{}, err
		}
		if dep.ProjectID != "" && v.ProjectID != dep.ProjectID {
			return apiVersion{}, fmt.Errorf("dependency version %s does not belong to project %s", v.ID, dep.ProjectID)
		}
		return v, nil
	}
	versions, err := c.versions(ctx, dep.ProjectID, gameVersion)
	if err != nil {
		return apiVersion{}, err
	}
	if len(versions) == 0 {
		return apiVersion{}, fmt.Errorf("no compatible version for required dependency %s", dep.ProjectID)
	}
	return versions[0], nil
}

// primaryFile returns the primary file and rejects anything that is not a hashed
// Modrinth CDN jar, so installs never reach for external URLs.
func primaryFile(files []file) (file, error) {
	if len(files) == 0 {
		return file{}, errors.New("no downloadable file")
	}
	f := files[0]
	for _, candidate := range files {
		if candidate.Primary {
			f = candidate
			break
		}
	}
	u, err := url.Parse(f.URL)
	if err != nil || u.Scheme != "https" || u.Host != "cdn.modrinth.com" {
		return file{}, errors.New("file is not hosted on the Modrinth CDN")
	}
	if f.Filename != path.Base(f.Filename) || !strings.HasSuffix(f.Filename, ".jar") {
		return file{}, fmt.Errorf("unsafe file name %q", f.Filename)
	}
	if !sha1Pattern.MatchString(f.Hashes["sha1"]) || !sha512Pattern.MatchString(f.Hashes["sha512"]) {
		return file{}, errors.New("file hashes are missing or invalid")
	}
	return f, nil
}

func (c *Client) project(ctx context.Context, projectID string) (apiProject, error) {
	if !identifier.MatchString(projectID) {
		return apiProject{}, errors.New("invalid Modrinth project ID")
	}
	var project apiProject
	err := c.get(ctx, "/project/"+projectID, nil, &project)
	return project, err
}

func (c *Client) versions(ctx context.Context, projectID, gameVersion string) ([]apiVersion, error) {
	if !identifier.MatchString(projectID) || gameVersion == "" {
		return nil, errors.New("valid Modrinth project ID and Minecraft version are required")
	}
	gameVersions, err := json.Marshal([]string{gameVersion})
	if err != nil {
		return nil, err
	}
	var versions []apiVersion
	params := url.Values{"loaders": {`["fabric"]`}, "game_versions": {string(gameVersions)}}
	if err := c.get(ctx, "/project/"+projectID+"/version", params, &versions); err != nil {
		return nil, err
	}
	versions = slices.DeleteFunc(versions, func(v apiVersion) bool {
		return v.ProjectID != projectID || !identifier.MatchString(v.ID) || !v.compatible(gameVersion)
	})
	slices.SortStableFunc(versions, func(a, b apiVersion) int {
		return b.DatePublished.Compare(a.DatePublished)
	})
	return versions, nil
}

func (c *Client) get(ctx context.Context, path string, params url.Values, target any) error {
	endpoint := apiURL + path
	if len(params) > 0 {
		endpoint += "?" + params.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "mine-easy/1.0 (Fabric mod manager)")
	req.Header.Set("Accept", "application/json")
	client := http.Client{
		Transport: c.Transport,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Modrinth %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Modrinth %s: HTTP %d", path, resp.StatusCode)
	}
	const maxResponseBytes = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read Modrinth %s: %w", path, err)
	}
	if len(body) > maxResponseBytes {
		return fmt.Errorf("Modrinth %s: response exceeds %d bytes", path, maxResponseBytes)
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("decode Modrinth %s: %w", path, err)
	}
	return nil
}
