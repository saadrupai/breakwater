// Package e2e covers web UIs: it discovers routes from the code, measures which routes end-to-end
// tests visit, and smoke-crawls a running app for broken pages and assets.
package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

// App is a web UI project and its end-to-end setup.
type App struct {
	Project   detect.Project `json:"project"`
	Framework string         `json:"framework"` // next, nuxt, sveltekit, remix, react, vue, angular, svelte
	E2E       string         `json:"e2e"`       // playwright, cypress or ""
	Installed bool           `json:"installed"` // the e2e tool is in node_modules
	Routes    []Route        `json:"routes"`
	E2EFiles  []string       `json:"e2e_files"`
}

// Route is one page of the app.
type Route struct {
	Path    string   `json:"path"`              // /orders/:id
	Source  string   `json:"source"`            // file that defines it
	Visited []string `json:"visited,omitempty"` // e2e files (and lines) that open it
}

var frameworks = []struct{ dep, name string }{
	{"next", "next"}, {"nuxt", "nuxt"}, {"@sveltejs/kit", "sveltekit"}, {"@remix-run/react", "remix"},
	{"@angular/core", "angular"}, {"vue", "vue"}, {"svelte", "svelte"}, {"react", "react"},
}

// Find returns the web UI projects in the workspace.
func Find(root string, invs []inventory.Inventory) []App {
	var out []App
	for _, inv := range invs {
		if inv.Project.Stack != detect.Node {
			continue
		}
		dir := filepath.Join(root, filepath.FromSlash(inv.Project.Path))
		deps := packageDeps(filepath.Join(dir, "package.json"))
		app := App{Project: inv.Project}
		for _, f := range frameworks {
			if deps[f.dep] {
				app.Framework = f.name
				break
			}
		}
		switch {
		case deps["@playwright/test"] || exists(dir, "playwright.config.ts") || exists(dir, "playwright.config.js"):
			app.E2E = "playwright"
			app.Installed = exists(dir, "node_modules/.bin/playwright")
		case deps["cypress"] || exists(dir, "cypress.config.ts") || exists(dir, "cypress.config.js"):
			app.E2E = "cypress"
			app.Installed = exists(dir, "node_modules/.bin/cypress")
		}
		if app.Framework == "" && app.E2E == "" {
			continue
		}
		app.Routes = Routes(root, inv, app.Framework)
		app.E2EFiles, app.Routes = visits(root, inv, app.Routes)
		out = append(out, app)
	}
	return out
}

func exists(dir, rel string) bool {
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return err == nil
}

func packageDeps(path string) map[string]bool {
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	out := map[string]bool{}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &pkg) == nil {
		for k := range pkg.Dependencies {
			out[k] = true
		}
		for k := range pkg.DevDependencies {
			out[k] = true
		}
	}
	return out
}

var (
	routeAttrRE = regexp.MustCompile(`<Route[^>]*\bpath=\{?["'` + "`" + `]([^"'` + "`" + `]*)["'` + "`" + `]`)
	routeKeyRE  = regexp.MustCompile(`\bpath\s*:\s*["'` + "`" + `]([^"'` + "`" + `]*)["'` + "`" + `]`)
	pageExts    = []string{".tsx", ".jsx", ".ts", ".js", ".vue", ".svelte", ".mdx"}
)

// Routes discovers pages from file-system routing (Next, Nuxt, SvelteKit, Remix) or from route
// declarations in code (React Router, Vue Router, Angular).
func Routes(root string, inv inventory.Inventory, framework string) []Route {
	seen := map[string]bool{}
	var out []Route
	add := func(path, src string) {
		path = normalize(path)
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, Route{Path: path, Source: src})
	}
	proj := inv.Project.Path
	strip := func(p string) string {
		if proj == "." {
			return p
		}
		return strings.TrimPrefix(p, proj+"/")
	}
	for _, f := range inv.Sources {
		rel := strip(f.Path)
		ext := filepath.Ext(rel)
		if !hasAny(ext, pageExts) {
			continue
		}
		noExt := strings.TrimSuffix(rel, ext)
		switch {
		case (framework == "next" || framework == "nuxt") && (strings.HasPrefix(rel, "pages/") || strings.HasPrefix(rel, "src/pages/")):
			r := strings.TrimPrefix(strings.TrimPrefix(noExt, "src/"), "pages")
			base := filepath.Base(r)
			if strings.HasPrefix(base, "_") || strings.HasPrefix(r, "/api/") || r == "/api" {
				continue
			}
			add(strings.TrimSuffix(r, "/index"), f.Path)
		case framework == "next" && (strings.HasPrefix(rel, "app/") || strings.HasPrefix(rel, "src/app/")) && filepath.Base(noExt) == "page":
			add(strings.TrimPrefix(strings.TrimPrefix(filepath.ToSlash(filepath.Dir(rel)), "src/"), "app"), f.Path)
		case framework == "sveltekit" && strings.HasPrefix(rel, "src/routes/") && strings.HasPrefix(filepath.Base(rel), "+page"):
			add(strings.TrimPrefix(filepath.ToSlash(filepath.Dir(rel)), "src/routes"), f.Path)
		case framework == "remix" && strings.HasPrefix(rel, "app/routes/"):
			name := strings.TrimPrefix(noExt, "app/routes/")
			if strings.HasPrefix(name, "_") && !strings.Contains(name, ".") {
				continue
			}
			add("/"+strings.ReplaceAll(strings.TrimSuffix(strings.TrimSuffix(name, "._index"), "_index"), ".", "/"), f.Path)
		}
	}
	if framework != "next" && framework != "nuxt" && framework != "sveltekit" && framework != "remix" {
		for _, f := range inv.Sources {
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
			if err != nil || !strings.Contains(string(data), "path") {
				continue
			}
			text := string(data)
			isRouter := strings.Contains(text, "Route") || strings.Contains(text, "createRouter") || strings.Contains(text, "Routes") || strings.Contains(text, "createBrowserRouter")
			if !isRouter {
				continue
			}
			for _, m := range routeAttrRE.FindAllStringSubmatch(text, -1) {
				add(m[1], f.Path)
			}
			for _, m := range routeKeyRE.FindAllStringSubmatch(text, -1) {
				if m[1] != "**" && m[1] != "*" {
					add(m[1], f.Path)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func hasAny(ext string, list []string) bool {
	for _, e := range list {
		if ext == e {
			return true
		}
	}
	return false
}

// normalize turns /orders/[id], /orders/$id, /orders/{id} and orders/:id into /orders/:id and
// drops route groups like (shop).
func normalize(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if strings.Contains(p, "://") || strings.HasPrefix(p, "#") {
		return ""
	}
	var segs []string
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		switch {
		case s == "":
		case strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")"):
			// route group: not part of the URL
		case strings.HasPrefix(s, "[[...") || strings.HasPrefix(s, "[..."):
			segs = append(segs, "*")
		case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
			segs = append(segs, ":"+strings.Trim(s, "[]"))
		case strings.HasPrefix(s, "$"):
			if s == "$" {
				segs = append(segs, "*")
			} else {
				segs = append(segs, ":"+s[1:])
			}
		case strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"):
			segs = append(segs, ":"+strings.Trim(s, "{}"))
		case s == "**" || s == "*":
			segs = append(segs, "*")
		default:
			segs = append(segs, s)
		}
	}
	return "/" + strings.Join(segs, "/")
}

var visitRE = regexp.MustCompile(`(?:page\.goto|cy\.visit|browser\.url|\.navigateTo|goto)\(\s*["'` + "`" + `]([^"'` + "`" + `]+)["'` + "`" + `]`)

// visits finds e2e test files and the routes they open.
func visits(root string, inv inventory.Inventory, routes []Route) ([]string, []Route) {
	type visit struct{ path, where string }
	var vs []visit
	var files []string
	for _, t := range inv.TestFiles {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(t)))
		if err != nil {
			continue
		}
		found := false
		for i, line := range strings.Split(string(data), "\n") {
			for _, m := range visitRE.FindAllStringSubmatch(line, -1) {
				found = true
				vs = append(vs, visit{cleanVisit(m[1]), t + ":" + itoa(i+1)})
			}
		}
		if found {
			files = append(files, t)
		}
	}
	for i := range routes {
		re := routePattern(routes[i].Path)
		for _, v := range vs {
			if re.MatchString(v.path) {
				routes[i].Visited = append(routes[i].Visited, v.where)
			}
		}
	}
	return files, routes
}

// cleanVisit strips the origin, query and fragment, and turns ${x} into a placeholder segment.
func cleanVisit(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			u = rest[j:]
		} else {
			u = "/"
		}
	}
	if strings.HasPrefix(u, "${") { // `${baseURL}/orders`
		if j := strings.IndexByte(u, '}'); j >= 0 {
			u = u[j+1:]
		}
	}
	for _, sep := range []string{"?", "#"} {
		if i := strings.Index(u, sep); i >= 0 {
			u = u[:i]
		}
	}
	u = regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(u, "x")
	if !strings.HasPrefix(u, "/") {
		u = "/" + u
	}
	return u
}

func routePattern(route string) *regexp.Regexp {
	var parts []string
	for _, s := range strings.Split(strings.Trim(route, "/"), "/") {
		switch {
		case s == "":
		case s == "*":
			parts = append(parts, `.*`)
		case strings.HasPrefix(s, ":"):
			parts = append(parts, `[^/]+`)
		default:
			parts = append(parts, regexp.QuoteMeta(s))
		}
	}
	return regexp.MustCompile(`^/` + strings.Join(parts, "/") + `/?$`)
}

func itoa(n int) string { return strconv.Itoa(n) }
