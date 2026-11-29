package e2e

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/saadrupai/breakwater/internal/apitest"
)

// Problem is one thing the smoke crawl found.
type Problem struct {
	Kind   string `json:"kind"` // broken page, broken asset, server error, slow page, unreachable
	URL    string `json:"url"`
	Status int    `json:"status,omitempty"`
	From   string `json:"from,omitempty"` // the page that links to it
	Detail string `json:"detail,omitempty"`
}

// CrawlResult summarises a smoke crawl.
type CrawlResult struct {
	Pages    int       `json:"pages"`
	Assets   int       `json:"assets"`
	Problems []Problem `json:"problems"`
}

var (
	hrefRE  = regexp.MustCompile(`(?i)<a\b[^>]*\bhref\s*=\s*["']([^"'#]+)`)
	assetRE = regexp.MustCompile(`(?i)<(?:script|img|source|iframe)\b[^>]*\bsrc\s*=\s*["']([^"']+)["']|<link\b[^>]*\bhref\s*=\s*["']([^"']+)["']`)
)

// Crawl visits same-origin pages from base (local addresses only), following links breadth-first
// and checking every page and asset. extra seeds paths discovered from the code (static routes),
// which matters for single-page apps whose links are rendered by JavaScript.
func Crawl(base string, extra []string, maxPages int, client *http.Client) (*CrawlResult, error) {
	start, err := apitest.LocalOnly(base)
	if err != nil {
		return nil, err
	}
	if maxPages <= 0 {
		maxPages = 50
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	res := &CrawlResult{}
	type item struct{ u, from string }
	queue := []item{{start.String(), ""}}
	for _, p := range extra {
		if !strings.Contains(p, ":") && !strings.Contains(p, "*") {
			if u, err := start.Parse(p); err == nil {
				queue = append(queue, item{u.String(), "(route in code)"})
			}
		}
	}
	seenPage, seenAsset := map[string]bool{}, map[string]bool{}
	for len(queue) > 0 && res.Pages < maxPages {
		it := queue[0]
		queue = queue[1:]
		key := strings.TrimSuffix(it.u, "/")
		if seenPage[key] {
			continue
		}
		seenPage[key] = true
		t0 := time.Now()
		resp, err := client.Get(it.u)
		took := time.Since(t0)
		res.Pages++
		if err != nil {
			res.Problems = append(res.Problems, Problem{Kind: "unreachable", URL: it.u, From: it.from, Detail: err.Error()})
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode >= 500:
			res.Problems = append(res.Problems, Problem{Kind: "server error", URL: it.u, Status: resp.StatusCode, From: it.from})
			continue
		case resp.StatusCode >= 400:
			res.Problems = append(res.Problems, Problem{Kind: "broken page", URL: it.u, Status: resp.StatusCode, From: it.from})
			continue
		}
		if took > 3*time.Second {
			res.Problems = append(res.Problems, Problem{Kind: "slow page", URL: it.u, Detail: fmt.Sprintf("%.1fs", took.Seconds())})
		}
		if !strings.Contains(resp.Header.Get("Content-Type"), "html") {
			continue
		}
		page, _ := url.Parse(it.u)
		html := string(body)
		for _, m := range hrefRE.FindAllStringSubmatch(html, -1) {
			if u, ok := sameOrigin(page, start, m[1]); ok && !seenPage[strings.TrimSuffix(u, "/")] {
				queue = append(queue, item{u, it.u})
			}
		}
		for _, m := range assetRE.FindAllStringSubmatch(html, -1) {
			ref := m[1]
			if ref == "" {
				ref = m[2]
			}
			if strings.HasPrefix(ref, "data:") {
				continue
			}
			u, ok := sameOrigin(page, start, ref)
			if !ok || seenAsset[u] {
				continue
			}
			seenAsset[u] = true
			res.Assets++
			ar, err := client.Get(u)
			if err != nil {
				res.Problems = append(res.Problems, Problem{Kind: "broken asset", URL: u, From: it.u, Detail: err.Error()})
				continue
			}
			ar.Body.Close()
			if ar.StatusCode >= 400 {
				res.Problems = append(res.Problems, Problem{Kind: "broken asset", URL: u, Status: ar.StatusCode, From: it.u})
			}
		}
	}
	sort.SliceStable(res.Problems, func(i, j int) bool { return rank(res.Problems[i].Kind) < rank(res.Problems[j].Kind) })
	return res, nil
}

func rank(kind string) int {
	return map[string]int{"server error": 0, "unreachable": 1, "broken page": 2, "broken asset": 3, "slow page": 4}[kind]
}

// sameOrigin resolves ref against page and keeps it only if it stays on the app's own origin.
func sameOrigin(page, start *url.URL, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "mailto:") || strings.HasPrefix(ref, "tel:") || strings.HasPrefix(ref, "javascript:") {
		return "", false
	}
	u, err := page.Parse(ref)
	if err != nil || u.Host != start.Host || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	u.Fragment = ""
	return u.String(), true
}
