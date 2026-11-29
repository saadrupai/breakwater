package e2e

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/saadrupai/breakwater/internal/detect"
	"github.com/saadrupai/breakwater/internal/inventory"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func apps(t *testing.T, root string) map[string]App {
	t.Helper()
	ws, err := detect.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]App{}
	for _, a := range Find(root, inventory.Build(ws)) {
		out[a.Project.Path] = a
	}
	return out
}

func paths(rs []Route) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Path)
	}
	return out
}

func TestRoutesPerFramework(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"next-pages/package.json":                  `{"name":"a","dependencies":{"next":"14","react":"18"}}`,
		"next-pages/pages/index.tsx":               "export default function Home() { return null }\n",
		"next-pages/pages/orders/[id].tsx":         "export default function O() { return null }\n",
		"next-pages/pages/_app.tsx":                "export default function App() { return null }\n",
		"next-pages/pages/api/orders.ts":           "export default function h() {}\n",
		"next-app/package.json":                    `{"name":"b","dependencies":{"next":"14"}}`,
		"next-app/src/app/page.tsx":                "export default function P() { return null }\n",
		"next-app/src/app/(shop)/cart/page.tsx":    "export default function P() { return null }\n",
		"next-app/src/app/blog/[...slug]/page.tsx": "export default function P() { return null }\n",
		"kit/package.json":                         `{"name":"c","devDependencies":{"@sveltejs/kit":"2"}}`,
		"kit/src/routes/+page.svelte":              "<h1>hi</h1>\n",
		"kit/src/routes/users/[id]/+page.svelte":   "<h1>user</h1>\n",
		"spa/package.json":                         `{"name":"d","dependencies":{"react":"18","react-router-dom":"6"}}`,
		"spa/src/App.tsx":                          "import { Routes, Route } from 'react-router-dom';\nexport const App = () => (<Routes>\n<Route path=\"/\" element={<Home/>} />\n<Route path=\"/orders/:id\" element={<Order/>} />\n</Routes>);\n",
		"vue/package.json":                         `{"name":"e","dependencies":{"vue":"3"}}`,
		"vue/src/router.ts":                        "import { createRouter } from 'vue-router';\nexport default createRouter({ routes: [ { path: '/', component: Home }, { path: '/settings', component: S } ] });\n",
		"api/package.json":                         `{"name":"f","dependencies":{"express":"4"}}`,
		"api/src/server.js":                        "app.get('/x', h)\n",
	})
	got := apps(t, root)
	want := map[string][]string{
		"next-pages": {"/", "/orders/:id"},
		"next-app":   {"/", "/blog/*", "/cart"},
		"kit":        {"/", "/users/:id"},
		"spa":        {"/", "/orders/:id"},
		"vue":        {"/", "/settings"},
	}
	for proj, w := range want {
		if p := paths(got[proj].Routes); !reflect.DeepEqual(p, w) {
			t.Errorf("%s routes: %v, want %v", proj, p, w)
		}
	}
	if _, ok := got["api"]; ok {
		t.Error("a backend-only Node project is not a web app")
	}
}

func TestE2ERouteCoverage(t *testing.T) {
	root := t.TempDir()
	write(t, root, map[string]string{
		"web/package.json":          `{"name":"web","dependencies":{"next":"14"},"devDependencies":{"@playwright/test":"1.49"}}`,
		"web/pages/index.tsx":       "export default () => null\n",
		"web/pages/cart.tsx":        "export default () => null\n",
		"web/pages/orders/[id].tsx": "export default () => null\n",
		"web/pages/admin.tsx":       "export default () => null\n",
		"web/e2e/shop.spec.ts":      "test('x', async ({ page }) => {\n  await page.goto('/');\n  await page.goto(`/orders/${id}?tab=items`);\n  await page.goto('http://localhost:3000/cart');\n});\n",
		"web/cypress/e2e/a.cy.ts":   "cy.visit('/cart')\n",
	})
	a := apps(t, root)["web"]
	if a.E2E != "playwright" || a.Installed {
		t.Errorf("playwright declared but not installed: %+v", a)
	}
	visited := map[string]int{}
	for _, r := range a.Routes {
		visited[r.Path] = len(r.Visited)
	}
	if visited["/"] != 1 || visited["/orders/:id"] != 1 || visited["/cart"] != 2 || visited["/admin"] != 0 {
		t.Errorf("visits: %v", visited)
	}
	if len(a.E2EFiles) != 2 {
		t.Errorf("e2e files: %v", a.E2EFiles)
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"/orders/[id]": "/orders/:id", "orders/:id": "/orders/:id", "/orders/$orderId": "/orders/:orderId",
		"/(group)/cart": "/cart", "/docs/[...slug]": "/docs/*", "": "/", "https://x.com": "", "/a/{id}": "/a/:id",
	} {
		if got := normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCrawlFindsBrokenPagesAndAssets(t *testing.T) {
	mux := http.NewServeMux()
	html := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		html(w, `<html><head><script src="/app.js"></script><link rel="stylesheet" href="/missing.css"></head>
<body><a href="/about">About</a> <a href="/gone">Old</a> <a href="/boom">Boom</a> <a href="https://example.com/x">ext</a> <a href="#top">top</a></body></html>`)
	})
	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) { html(w, `<a href="/">home</a>`) })
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("1")) })
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "panic", 500) })
	mux.HandleFunc("/settings", func(w http.ResponseWriter, r *http.Request) { html(w, "ok") })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := Crawl(srv.URL, []string{"/settings", "/orders/:id"}, 20, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, p := range res.Problems {
		got[strings.TrimPrefix(p.URL, srv.URL)] = p.Kind
	}
	want := map[string]string{"/boom": "server error", "/gone": "broken page", "/missing.css": "broken asset"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("problems: %v, want %v", got, want)
	}
	// /, /about, /gone, /boom from links plus /settings from the code; never example.com
	if res.Pages != 5 || res.Assets != 2 {
		t.Errorf("pages %d assets %d", res.Pages, res.Assets)
	}
	if _, err := Crawl("http://example.com", nil, 5, nil); err == nil {
		t.Error("non-local sites must be refused")
	}
}
