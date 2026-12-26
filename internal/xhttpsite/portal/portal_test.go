package portal

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const testSeed = "9ac7f413f90782a2ab30b434370c5b63"

func getPage(t *testing.T, handler http.Handler, method, path string, status int) *httptest.ResponseRecorder {
	t.Helper()
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(method, path, nil))
	if res.Code != status {
		t.Fatalf("%s %s: got %d, want %d", method, path, res.Code, status)
	}
	return res
}

func TestVideoPortalLinksAndAssetsAreSelfContained(t *testing.T) {
	links := regexp.MustCompile(`\b(?:href|src)="([^"]+)"`)
	for _, theme := range []string{"cinema", "travel", "music", "nature", "tech", "sport", "culture"} {
		t.Run(theme, func(t *testing.T) {
			handler, err := New(theme, testSeed)
			if err != nil {
				t.Fatal(err)
			}
			frontier := []string{"/"}
			visited := map[string]bool{}
			for len(frontier) > 0 {
				path := frontier[0]
				frontier = frontier[1:]
				if visited[path] {
					continue
				}
				visited[path] = true
				res := getPage(t, handler, http.MethodGet, path, http.StatusOK)
				body := res.Body.String()
				if strings.HasPrefix(res.Header().Get("Content-Type"), "text/html") {
					for _, match := range links.FindAllStringSubmatch(body, -1) {
						if !strings.HasPrefix(match[1], "/") || strings.HasPrefix(match[1], "//") {
							t.Fatalf("asset %q on %s is not local", match[1], path)
						}
						frontier = append(frontier, match[1])
					}
				}
				if strings.HasPrefix(path, "/watch/") && (!strings.Contains(body, `role="status"`) || strings.Contains(body, "<video") || strings.Contains(body, "<script")) {
					t.Fatalf("watch page %s must use a static loading indicator", path)
				}
				if strings.HasPrefix(path, "/art/") {
					decoder := xml.NewDecoder(strings.NewReader(body))
					for {
						_, err := decoder.Token()
						if errors.Is(err, io.EOF) {
							break
						}
						if err != nil {
							t.Fatalf("invalid SVG at %s: %v", path, err)
						}
					}
				}
			}
			for _, path := range []string{"/about", "/contact", "/category/all", "/category/features", "/category/field-notes", "/category/perspectives", "/assets/portal.css", "/watch/1", "/watch/6"} {
				if !visited[path] {
					t.Errorf("required path %s is unreachable from home", path)
				}
			}
		})
	}
}

func TestPortalRoutesMissingPagesAndHead(t *testing.T) {
	handler, err := New("cinema", testSeed)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/watch/4", http.StatusOK},
		{"/category/unknown", http.StatusNotFound},
		{"/watch/7", http.StatusNotFound},
		{"/watch%2f1", http.StatusNotFound},
		{"/art/absent.svg", http.StatusNotFound},
	} {
		body := getPage(t, handler, http.MethodGet, tc.path, tc.status).Body
		head := getPage(t, handler, http.MethodHead, tc.path, tc.status)
		if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(body.Len()) {
			t.Errorf("HEAD %s returned body length %d and Content-Length %q, want empty body and Content-Length %d", tc.path, head.Body.Len(), head.Header().Get("Content-Length"), body.Len())
		}
	}
	rejected := getPage(t, handler, http.MethodPost, "/contact", http.StatusMethodNotAllowed)
	if got := rejected.Header().Get("Allow"); got != "GET, HEAD" {
		t.Errorf("method rejection Allow = %q", got)
	}
}

func TestPortalSeedKeepsAnEditionStableAndVariesTheDesign(t *testing.T) {
	makeHome := func(seed string) string {
		t.Helper()
		handler, err := New("nature", seed)
		if err != nil {
			t.Fatal(err)
		}
		return getPage(t, handler, http.MethodGet, "/", http.StatusOK).Body.String()
	}
	baseline := makeHome(testSeed)
	if repeated := makeHome(strings.ToUpper(testSeed)); repeated != baseline {
		t.Fatal("same hexadecimal seed changed the page")
	}
	var languages, layouts, palettes map[string]bool
	languages, layouts, palettes = map[string]bool{}, map[string]bool{}, map[string]bool{}
	attributes := regexp.MustCompile(`lang="([a-z]+)".*?<body data-palette="([a-z]+)" data-layout="([a-z]+)"`)
	for i := 0; i < 32; i++ {
		body := makeHome(fmt.Sprintf("%032x", i))
		match := attributes.FindStringSubmatch(strings.ReplaceAll(body, "\n", " "))
		if len(match) != 4 {
			t.Fatal("edition omitted language, layout or palette attributes")
		}
		languages[match[1]], palettes[match[2]], layouts[match[3]] = true, true, true
	}
	if len(languages) != 2 || len(layouts) != 3 || len(palettes) != 4 {
		t.Fatalf("insufficient edition variety: %v, %v, %v", languages, layouts, palettes)
	}
}

func TestNewRejectsUnconfiguredThemesAndMalformedSeeds(t *testing.T) {
	for _, theme := range []string{"", "random", "Cinema", "nature/../sport"} {
		if ValidTheme(theme) {
			t.Fatalf("invalid theme %q accepted", theme)
		}
		if handler, err := New(theme, testSeed); handler != nil || err == nil {
			t.Fatalf("New(%q, valid seed) = %v, %v", theme, handler, err)
		}
	}
	for _, seed := range []string{"", "zQ", "abc", strings.Repeat("a", 130)} {
		if handler, err := New("nature", seed); handler != nil || err == nil {
			t.Fatalf("New(valid theme, %q) = %v, %v", seed, handler, err)
		}
	}
}
