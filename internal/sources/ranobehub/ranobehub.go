package ranobehub

import (
	"context"
	"fmt"
	stdhtml "html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Mimic890/yomibako/internal/imgutil"
	"github.com/Mimic890/yomibako/internal/source"
	"github.com/Mimic890/yomibako/internal/xhtml"
)

// Source implements source.NovelSource for ranobehub.org.
type Source struct {
	Client *Client

	mu           sync.Mutex
	volumeTitles map[string]map[string]string
}

// New returns a source with the public defaults.
func New() *Source { return &Source{Client: NewClient()} }

// NewWithBase returns a source pointing at another host, used by tests.
func NewWithBase(base string) *Source {
	client := NewClient()
	client.Base = strings.TrimRight(base, "/")
	return &Source{Client: client}
}

// Name implements source.Source.
func (s *Source) Name() string { return "ranobehub" }

// Kind implements source.Source.
func (s *Source) Kind() source.Kind { return source.KindNovel }

// SetToken is a no-op: RanobeHub authorises through cookies.
func (s *Source) SetToken(string) {}

// SetCookies implements the registry's cookie hook.
func (s *Source) SetCookies(value string) { s.Client.SetCookies(value) }

var (
	h1Pattern     = regexp.MustCompile(`(?is)<h1[^>]*>([\s\S]*?)</h1>`)
	descPattern   = regexp.MustCompile(`(?is)id="book-description"[^>]*>([\s\S]*?)</div>`)
	coverPattern  = regexp.MustCompile(`/_next/image\?url=([^"&]+)`)
	authorPattern = regexp.MustCompile(`(?is)book-author-byline[\s\S]{0,400}?<a[^>]*>([\s\S]{0,200}?)</a>`)
	tagPattern    = regexp.MustCompile(`<[^>]+>`)
	// bookIDPattern reads the book id out of the chapter list the page renders. The JSON sits inside
	// a script string, so the quotes around the key arrive escaped; both forms are accepted.
	bookIDPattern = regexp.MustCompile(`bookId\\?":\s*(\d+)`)
	// volumeTitlePattern reads the volume names the page renders: {"number":1,"title":"Том 1.
	// Детство","statusId":2,...}. statusId keeps chapter rows (number + title too) out of the map.
	volumeTitlePattern = regexp.MustCompile(`\\?"number\\?":(\d+),\\?"title\\?":\\?"([^"\\]{1,120})\\?",\\?"statusId\\?":`)
)

// Search implements source.Source.
func (s *Source) Search(ctx context.Context, query string, page int) (source.SearchResult, error) {
	target := fmt.Sprintf("%s/api/search?q=%s", s.Client.Base, url.QueryEscape(query))
	var response searchResponse
	if err := s.Client.getJSON(ctx, target, &response); err != nil {
		return source.SearchResult{}, err
	}

	items := make([]source.SearchItem, 0, len(response.Books))
	for _, book := range response.Books {
		slug := book.Slug
		if slug == "" {
			slug = strconv.Itoa(book.ID)
		} else {
			slug = fmt.Sprintf("%d-%s", book.ID, bookslug(book.Slug))
		}
		items = append(items, source.SearchItem{
			Slug:     slug,
			Title:    book.Title,
			CoverURL: s.Client.Base + book.PosterURL,
			URL:      s.Client.Base + "/ranobe/" + slug,
		})
	}
	return source.SearchResult{Items: items, Page: page}, nil
}

// bookslug keeps only the part that belongs in a page path.
func bookslug(slug string) string {
	if index := strings.Index(slug, "/"); index >= 0 {
		return slug[index+1:]
	}
	return slug
}

// Title implements source.Source by reading the card from the page.
func (s *Source) Title(ctx context.Context, slug string) (source.Title, error) {
	path, id := normalizeSlug(slug)
	id, err := s.resolveID(ctx, path, id)
	if err != nil {
		return source.Title{}, err
	}

	page, err := s.Client.get(ctx, s.Client.Base+"/ranobe/"+path, "text/html")
	if err != nil {
		return source.Title{}, err
	}
	document := string(page)

	title := ""
	if match := h1Pattern.FindStringSubmatch(document); match != nil {
		title = strings.TrimSpace(tagPattern.ReplaceAllString(match[1], ""))
	}
	description := ""
	if match := descPattern.FindStringSubmatch(document); match != nil {
		description = xhtml.Text(match[1])
	}
	cover := ""
	if match := coverPattern.FindStringSubmatch(document); match != nil {
		if decoded, err := url.QueryUnescape(match[1]); err == nil {
			cover = s.Client.Base + decoded
		}
	}
	authors := make([]string, 0, 1)
	if match := authorPattern.FindStringSubmatch(document); match != nil {
		if name := strings.TrimSpace(tagPattern.ReplaceAllString(match[1], "")); name != "" {
			authors = append(authors, name)
		}
	}
	if title == "" {
		return source.Title{}, fmt.Errorf("ranobehub: страница %s без названия", path)
	}

	return source.Title{
		Slug:        canonicalSlug(id, path),
		Title:       title,
		Description: description,
		Authors:     authors,
		CoverURL:    cover,
		SourceURL:   s.Client.Base + "/ranobe/" + path,
	}, nil
}

// Chapters implements source.Source. The API pages through chapters 250 at a time.
func (s *Source) Chapters(ctx context.Context, slug string) ([]source.Chapter, error) {
	path, id := normalizeSlug(slug)
	id, err := s.resolveID(ctx, path, id)
	if err != nil {
		return nil, err
	}

	const pageSize = 250
	var items []chapterItem
	for offset := 0; ; offset += pageSize {
		target := fmt.Sprintf("%s/api/books/%d/chapters?limit=%d&offset=%d", s.Client.Base, id, pageSize, offset)
		var response chaptersResponse
		if err := s.Client.getJSON(ctx, target, &response); err != nil {
			return nil, err
		}
		items = append(items, response.Items...)
		if len(response.Items) < pageSize || (response.Total > 0 && len(items) >= response.Total) {
			break
		}
	}

	chapters := make([]source.Chapter, 0, len(items))
	for _, item := range items {
		volume := ""
		if item.Volume > 0 {
			volume = strconv.Itoa(item.Volume)
		}
		chapter := source.Chapter{
			Index:   item.Number,
			Volume:  volume,
			Number:  numberString(item.Number),
			Name:    item.Title,
			Ref:     strconv.Itoa(item.ID),
			Updated: chapterTime(item.ChangedAt),
		}
		chapter.DisplayTitle = displayTitle(volume, item.Number, item.Title)
		chapters = append(chapters, chapter)
	}
	return chapters, nil
}

// chapterTime reads the time the API reports, or the zero time when it is missing or broken.
func chapterTime(value *string) time.Time {
	if value == nil || strings.TrimSpace(*value) == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*value))
	if err != nil {
		return time.Time{}
	}
	return at
}

// numberString prints a chapter number the way the site does: "18.1", not "18.100000".
func numberString(number float64) string {
	return strconv.FormatFloat(number, 'f', -1, 64)
}

// displayTitle keeps the name the site gives a chapter ("Пролог", "Бонусная глава 5: ..."): the
// volume is a page of its own, and a chapter is not "Том 1 Глава 2" there. The number is only a
// fallback for a chapter the site left untitled.
func displayTitle(volume string, number float64, name string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	switch {
	case volume != "" && number > 0:
		return "Том " + volume + " Глава " + numberString(number)
	case number > 0:
		return "Глава " + numberString(number)
	}
	return name
}

// VolumeTitles implements source.VolumeTitler: the page names its volumes, the chapter API does not.
// One page fetch per title is enough, so the answer is kept for the process.
func (s *Source) VolumeTitles(ctx context.Context, slug string) (map[string]string, error) {
	path, _ := normalizeSlug(slug)

	s.mu.Lock()
	cached, ok := s.volumeTitles[path]
	s.mu.Unlock()
	if ok {
		return cached, nil
	}

	page, err := s.Client.get(ctx, s.Client.Base+"/ranobe/"+path, "text/html")
	if err != nil {
		return nil, err
	}
	titles := make(map[string]string, 32)
	for _, match := range volumeTitlePattern.FindAllSubmatch(page, -1) {
		titles[string(match[1])] = stdhtml.UnescapeString(string(match[2]))
	}

	s.mu.Lock()
	if s.volumeTitles == nil {
		s.volumeTitles = make(map[string]map[string]string, 4)
	}
	s.volumeTitles[path] = titles
	s.mu.Unlock()
	return titles, nil
}

// resolveID finds the numeric book id the API needs. A link may carry it in the slug
// ("1246-mushoku-tensei-ln"), but the site also answers a short slug ("mushoku-tensei-ln") and then
// only the chapter list it renders says which book that is. The most common bookId on the page wins,
// so a nearby "similar titles" block cannot hijack the answer.
func (s *Source) resolveID(ctx context.Context, path string, id int) (int, error) {
	if id > 0 {
		return id, nil
	}
	page, err := s.Client.get(ctx, s.Client.Base+"/ranobe/"+path, "text/html")
	if err != nil {
		return 0, err
	}
	if found := frequentID(bookIDPattern.FindAllSubmatch(page, -1)); found > 0 {
		return found, nil
	}
	return 0, fmt.Errorf("ranobehub: не разобрал ссылку %q: на странице нет номера тайтла", path)
}

// frequentID picks the book id the page mentions most often.
func frequentID(matches [][][]byte) int {
	counts := make(map[int]int, len(matches))
	for _, match := range matches {
		if id, err := strconv.Atoi(string(match[1])); err == nil && id > 0 {
			counts[id]++
		}
	}
	best, bestCount := 0, 0
	for id, count := range counts {
		if count > bestCount || (count == bestCount && id < best) {
			best, bestCount = id, count
		}
	}
	return best
}

// canonicalSlug is what state.json keeps: "1246-mushoku-tensei-ln". The page redirects that form to
// the short slug, and the id in it saves a round trip when the chapters are read later.
func canonicalSlug(id int, path string) string {
	if path == strconv.Itoa(id) {
		return path
	}
	if index := strings.Index(path, "-"); index > 0 {
		if _, err := strconv.Atoi(path[:index]); err == nil {
			return path
		}
	}
	return strconv.Itoa(id) + "-" + path
}

// chapterID digs the chapter id out of the value stored when the list was read.
func chapterID(chapter source.Chapter) int {
	if id, err := strconv.Atoi(strings.TrimSpace(chapter.Ref)); err == nil && id > 0 {
		return id
	}
	return 0
}

// Chapter implements source.NovelSource.
func (s *Source) Chapter(ctx context.Context, slug string, chapter source.Chapter) (source.ChapterContent, error) {
	id := chapterID(chapter)
	if id == 0 {
		return source.ChapterContent{}, fmt.Errorf("ranobehub: у главы %q нет идентификатора", chapter.DisplayTitle)
	}

	var response chapterResponse
	if err := s.Client.getJSON(ctx, fmt.Sprintf("%s/api/chapters/%d", s.Client.Base, id), &response); err != nil {
		return source.ChapterContent{}, err
	}

	body := response.Chapter.HTML

	var images []source.Image
	names := make(map[string]string, 8)

	html := xhtml.FromHTML(body, xhtml.Options{
		ResolveImage: func(src string) string {
			abs := src
			if strings.HasPrefix(src, "/") {
				abs = s.Client.Base + src
			}
			if _, ok := names[abs]; !ok {
				image, err := s.Client.FetchImage(ctx, abs)
				if err != nil {
					return ""
				}
				ext := imgutil.Extension(image.MediaType)
				if ext == "" {
					return ""
				}
				name := fmt.Sprintf("img-%s.%s", imgutil.Hash(abs), ext)
				image.FileName = name
				images = append(images, image)
				names[abs] = name
			}
			return "../images/" + names[abs]
		},
	})

	if strings.TrimSpace(html) == "" {
		return source.ChapterContent{}, fmt.Errorf("ranobehub: глава %q пустая", chapter.DisplayTitle)
	}
	return source.ChapterContent{Title: chapter.DisplayTitle, HTML: html, Text: xhtml.Text(body), Images: images}, nil
}

// VolumeCovers implements source.NovelSource: RanobeHub keeps one cover per title.
func (s *Source) VolumeCovers(context.Context, string) (map[string]string, error) {
	return map[string]string{}, nil
}

// FetchImage implements source.Source.
func (s *Source) FetchImage(ctx context.Context, rawURL string) (source.Image, error) {
	return s.Client.FetchImage(ctx, rawURL)
}
