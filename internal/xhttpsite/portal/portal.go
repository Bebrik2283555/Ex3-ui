package portal

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

//go:embed page.html
var pageSource string

//go:embed poster.svg
var posterSource string

//go:embed portal.css
var stylesheet []byte

var (
	pageTemplate   = template.Must(template.New("page").Parse(pageSource))
	posterTemplate = template.Must(template.New("poster").Parse(posterSource))
)

type labels struct {
	Home, About, Contact, Categories, Featured, Browse, Watch     string
	Loading, Related, Unavailable, Return, AboutBody, ContactBody string
	ContactNote, Archive, AllVideos, SiteCaption                  string
}

var english = labels{
	Home: "Discover", About: "About", Contact: "Contact", Categories: "Collections",
	Featured: "Featured film", Browse: "Browse the collection", Watch: "Watch film",
	Loading: "Loading video", Related: "More in the collection", Unavailable: "Page not found", Return: "Back to discover",
	AboutBody:   "An independent video journal for short films and visual essays. Browse by collection or start with the featured film.",
	ContactBody: "For editorial enquiries, contact the person or organisation that shared this journal with you.",
	ContactNote: "This website has no contact form, accounts or mailing list.",
	Archive:     "The archive", AllVideos: "All films", SiteCaption: "An independent video journal",
}

var russian = labels{
	Home: "Главная", About: "О журнале", Contact: "Контакты", Categories: "Подборки",
	Featured: "Фильм недели", Browse: "Смотреть подборку", Watch: "Смотреть фильм",
	Loading: "Видео загружается", Related: "Ещё из подборки", Unavailable: "Страница не найдена", Return: "На главную",
	AboutBody:   "Независимый видеожурнал о коротком метре и визуальных эссе. Откройте одну из подборок или начните с фильма недели.",
	ContactBody: "По вопросам о журнале обращайтесь к человеку или организации, от которых вы получили ссылку.",
	ContactNote: "На сайте нет формы обратной связи, регистрации и рассылок.",
	Archive:     "Архив", AllVideos: "Все фильмы", SiteCaption: "Независимый видеожурнал",
}

type category struct {
	Name, URL string
}

type video struct {
	Title, Description, Duration, URL, Poster string
	Category                                  category
}

type page struct {
	Name, Lang, Palette, Layout, Kind, Title, Intro string
	Labels                                          labels
	Categories                                      []category
	Films                                           []video
	Feature                                         video
}

type poster struct {
	Theme, Dark, Light, Accent string
	Center, Horizon, Radius    int
}

type asset struct {
	body      []byte
	mediaType string
}

type portal struct {
	assets   map[string]asset
	notFound asset
}

// ValidTheme reports whether theme names one of the supported collections.
func ValidTheme(theme string) bool {
	_, ok := catalog[theme]
	return ok
}

// New prepares a deterministic, read-only video journal with local assets.
func New(theme, seed string) (http.Handler, error) {
	translations, ok := catalog[theme]
	if !ok {
		return nil, fmt.Errorf("invalid portal theme %q", theme)
	}
	if len(seed) == 0 || len(seed) > 128 {
		return nil, fmt.Errorf("invalid portal seed length")
	}
	seedBytes, err := hex.DecodeString(seed)
	if err != nil {
		return nil, fmt.Errorf("invalid hexadecimal portal seed: %w", err)
	}
	variant := sha256.Sum256(append([]byte(theme+":"), seedBytes...))
	p := &portal{assets: map[string]asset{"/assets/portal.css": {stylesheet, "text/css; charset=utf-8"}}}
	data := page{Labels: english, Lang: "en"}
	edition := translations.English
	if variant[0]%2 == 1 {
		data.Labels, data.Lang = russian, "ru"
		edition = translations.Russian
	}
	data.Name = edition.Names[int(variant[1])%len(edition.Names)]
	data.Palette = [...]string{"sea", "ember", "iris", "moss"}[variant[2]%4]
	data.Layout = [...]string{"split", "banner", "reverse"}[variant[3]%3]
	data.Intro = edition.Openings[int(variant[4])%len(edition.Openings)]
	for i, name := range edition.Groups {
		data.Categories = append(data.Categories, category{name, "/category/" + categorySlugs[i]})
	}
	var films []video
	for i, title := range edition.Titles {
		id := strconv.Itoa(i + 1)
		film := video{
			Title: title, Description: edition.Descriptions[i%len(edition.Descriptions)],
			URL: "/watch/" + id, Poster: "/art/" + theme + "-" + id + ".svg", Category: data.Categories[i%len(data.Categories)],
			Duration: fmt.Sprintf("%d:%02d", 4+int(variant[9+i])%14, int(variant[15+i])%60),
		}
		films = append(films, film)
		colors := posterPalettes[(int(variant[5])+i)%len(posterPalettes)]
		art := poster{theme, colors[0], colors[1], colors[2], 220 + int(variant[21+i])*2, 270 + int(variant[i])%140, 65 + int(variant[6+i])%95}
		if err := p.render(film.Poster, "image/svg+xml", posterTemplate, art); err != nil {
			return nil, err
		}
	}
	feature := int(variant[5]) % len(films)
	data.Feature, data.Films = films[feature], append(append([]video{}, films[feature+1:]...), films[:feature]...)
	data.Kind, data.Title = "home", data.Labels.Home
	if err := p.renderPage("/", data); err != nil {
		return nil, err
	}
	data.Kind, data.Title, data.Films = "category", data.Labels.AllVideos, films
	if err := p.renderPage("/category/all", data); err != nil {
		return nil, err
	}
	for _, group := range data.Categories {
		data.Title, data.Films = group.Name, nil
		for _, film := range films {
			if film.Category == group {
				data.Films = append(data.Films, film)
			}
		}
		if err := p.renderPage(group.URL, data); err != nil {
			return nil, err
		}
	}
	for _, film := range films {
		data.Kind, data.Title, data.Feature, data.Films = "watch", film.Title, film, nil
		for _, related := range films {
			if related.URL != film.URL && related.Category == film.Category {
				data.Films = append(data.Films, related)
			}
		}
		if err := p.renderPage(film.URL, data); err != nil {
			return nil, err
		}
	}
	for _, info := range []struct{ path, kind, title string }{
		{"/about", "about", data.Labels.About},
		{"/contact", "contact", data.Labels.Contact},
		{"/404", "missing", data.Labels.Unavailable},
	} {
		data.Kind, data.Title = info.kind, info.title
		if err := p.renderPage(info.path, data); err != nil {
			return nil, err
		}
	}
	p.notFound = p.assets["/404"]
	delete(p.assets, "/404")
	return p, nil
}

func (p *portal) renderPage(path string, data page) error {
	return p.render(path, "text/html; charset=utf-8", pageTemplate, data)
}

func (p *portal) render(path, mediaType string, tmpl *template.Template, data any) error {
	var body bytes.Buffer
	if err := tmpl.Execute(&body, data); err != nil {
		return fmt.Errorf("render portal path %s: %w", path, err)
	}
	p.assets[path] = asset{body.Bytes(), mediaType}
	return nil
}

func (p *portal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	file, ok := p.assets[r.URL.Path]
	if !ok || strings.Contains(r.URL.EscapedPath(), "%") {
		w.Header().Set("Content-Type", p.notFound.mediaType)
		w.Header().Set("Content-Length", strconv.Itoa(len(p.notFound.body)))
		w.WriteHeader(http.StatusNotFound)
		if r.Method == http.MethodGet {
			_, _ = w.Write(p.notFound.body)
		}
		return
	}
	w.Header().Set("Content-Type", file.mediaType)
	http.ServeContent(w, r, r.URL.Path, time.Time{}, bytes.NewReader(file.body))
}
