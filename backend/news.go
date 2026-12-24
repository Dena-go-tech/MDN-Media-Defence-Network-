package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type News struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary"`
	Body      string    `json:"body"`
	ImageURL  string    `json:"image_url"`
	Category  string    `json:"category"`
	Featured  bool      `json:"featured"`
	Published bool      `json:"published"`
	CreatedAt time.Time `json:"created_at"`
	KY        NewsText  `json:"ky,omitzero"` // Kyrgyz translation, admin only
	// Set on news imported from a channel's feed.
	SourceID   *int64 `json:"source_id"` // null once the channel is deleted
	SourceName string `json:"source_name"`
	SourceURL  string `json:"source_url"`
}

const newsCols = `id, title, summary, body, image_url, category, featured, published, created_at, ky, source_id, source_name, source_url`

// Lists show only the newest imports of each channel, so a busy agency neither floods
// the page nor pushes out a channel that posts rarely.
const (
	publicNewsFilter = `WHERE published AND (source_url = '' OR featured OR id IN (
		SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY source_name ORDER BY created_at DESC) AS n
			FROM news WHERE source_url <> '' AND published) ranked WHERE n <= 5))`
	adminNewsFilter = `WHERE source_url = '' OR featured OR id IN (
		SELECT id FROM (SELECT id, row_number() OVER (PARTITION BY source_name ORDER BY created_at DESC) AS n
			FROM news WHERE source_url <> '') ranked WHERE n <= 100)`
)

func (a *App) queryNews(r *http.Request, where string) ([]News, error) {
	return a.selectNews(r, where+` ORDER BY featured DESC, created_at DESC`)
}

func (a *App) selectNews(r *http.Request, tail string, args ...any) ([]News, error) {
	rows, err := a.db.Query(r.Context(), `SELECT `+newsCols+` FROM news `+tail, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []News{}
	for rows.Next() {
		var n News
		if err := rows.Scan(&n.ID, &n.Title, &n.Summary, &n.Body, &n.ImageURL, &n.Category, &n.Featured, &n.Published, &n.CreatedAt, &n.KY, &n.SourceID, &n.SourceName, &n.SourceURL); err != nil {
			return nil, err
		}
		list = append(list, n)
	}
	return list, rows.Err()
}

const (
	feedDefaultLimit = 12
	feedMaxLimit     = 50
)

// feedQuery reads the paging parameters of the news feed, falling back to the first page
// of the newest news. The ORDER BY comes from a fixed pair of strings, never from the request.
func feedQuery(q url.Values) (limit, offset int, order string) {
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 {
		limit = feedDefaultLimit
	}
	limit = min(limit, feedMaxLimit)
	offset, err = strconv.Atoi(q.Get("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}
	// id settles ties, so items sharing a timestamp cannot repeat or vanish between pages.
	order = "created_at DESC, id DESC"
	if q.Get("sort") == "old" {
		order = "created_at ASC, id ASC"
	}
	return limit, offset, order
}

const (
	searchMaxRunes = 200
	searchMaxWords = 8
	searchMinStem  = 4
)

// softEndings are the vowels and signs Russian and Kyrgyz words change at the end.
const softEndings = "аеёиоуыэюяйьъөү"

// searchPatterns turns a search box query into ILIKE patterns, one per word; a news item
// must contain all of them. Only letters and digits survive, so no LIKE wildcard can come
// from the user. A long Cyrillic word loses its changing ending, so "журналисты" also
// finds "журналистов". An empty result (never nil: a NULL array matches nothing) means
// no search.
func searchPatterns(query string) []string {
	if r := []rune(query); len(r) > searchMaxRunes {
		query = string(r[:searchMaxRunes])
	}
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	// One-letter words ("в", "и") match nearly everything; keep them only when nothing else is left.
	long := words[:0:0]
	for _, w := range words {
		if utf8.RuneCountInString(w) > 1 {
			long = append(long, w)
		}
	}
	if len(long) > 0 {
		words = long
	}
	patterns := []string{}
	seen := map[string]bool{}
	for _, w := range words {
		w = stemWord(w)
		if seen[w] {
			continue
		}
		seen[w] = true
		patterns = append(patterns, "%"+w+"%")
		if len(patterns) == searchMaxWords {
			break
		}
	}
	return patterns
}

func stemWord(w string) string {
	r := []rune(w)
	if !unicode.Is(unicode.Cyrillic, r[0]) {
		return w
	}
	for i := 0; i < 2 && len(r) > searchMinStem && strings.ContainsRune(softEndings, r[len(r)-1]); i++ {
		r = r[:len(r)-1]
	}
	return string(r)
}

// Searched text: both languages and the channel name, so "kloop" finds the channel's news.
const (
	searchText  = `concat_ws(' ', title, summary, body, source_name, ky->>'title', ky->>'summary', ky->>'body')`
	searchTitle = `concat_ws(' ', title, ky->>'title')`
)

// newsFeed serves the endless news list one page at a time: all published news, or with
// ?q= the ones matching a search, those with every word in the title first.
func (a *App) newsFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset, order := feedQuery(q)
	// ILIKE ALL over an empty array is true, so without a search both conditions drop out.
	list, err := a.selectNews(r, `WHERE published AND ($1 = '' OR category = $1) AND `+searchText+` ILIKE ALL ($4::text[])
		ORDER BY `+searchTitle+` ILIKE ALL ($4::text[]) DESC, `+order+` LIMIT $2 OFFSET $3`,
		q.Get("category"), limit, offset, searchPatterns(q.Get("q")))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	lang := reqLang(r)
	for i := range list {
		list[i].localize(lang)
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *App) listNews(w http.ResponseWriter, r *http.Request) {
	list, err := a.queryNews(r, publicNewsFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	lang := reqLang(r)
	for i := range list {
		list[i].localize(lang)
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *App) adminListNews(w http.ResponseWriter, r *http.Request) {
	list, err := a.queryNews(r, adminNewsFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *App) getNews(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	var n News
	err := a.db.QueryRow(r.Context(), `SELECT `+newsCols+` FROM news WHERE id = $1 AND published`, id).
		Scan(&n.ID, &n.Title, &n.Summary, &n.Body, &n.ImageURL, &n.Category, &n.Featured, &n.Published, &n.CreatedAt, &n.KY, &n.SourceID, &n.SourceName, &n.SourceURL)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	n.localize(reqLang(r))
	writeJSON(w, http.StatusOK, n)
}

func decodeNews(w http.ResponseWriter, r *http.Request) (*News, bool) {
	var n News
	if err := readJSON(r, &n); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return nil, false
	}
	n.Title = strings.TrimSpace(n.Title)
	n.Category = strings.TrimSpace(n.Category)
	n.KY.Title = strings.TrimSpace(n.KY.Title)
	n.KY.Summary = strings.TrimSpace(n.KY.Summary)
	n.KY.Body = strings.TrimSpace(n.KY.Body)
	if n.Title == "" {
		writeError(w, http.StatusBadRequest, "title is required")
		return nil, false
	}
	return &n, true
}

func (a *App) createNews(w http.ResponseWriter, r *http.Request) {
	n, ok := decodeNews(w, r)
	if !ok {
		return
	}
	// An optional created_at lets imports keep the original publication date.
	var created *time.Time
	if !n.CreatedAt.IsZero() {
		created = &n.CreatedAt
	}
	err := a.db.QueryRow(r.Context(), `
		INSERT INTO news (title, summary, body, image_url, category, featured, published, created_at, ky)
		VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8, now()), $9) RETURNING id, created_at`,
		n.Title, n.Summary, n.Body, n.ImageURL, n.Category, n.Featured, n.Published, created, n.KY).Scan(&n.ID, &n.CreatedAt)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	writeJSON(w, http.StatusCreated, n)
}

func (a *App) updateNews(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	n, ok := decodeNews(w, r)
	if !ok {
		return
	}
	tag, err := a.db.Exec(r.Context(), `
		UPDATE news SET title=$1, summary=$2, body=$3, image_url=$4, category=$5, featured=$6, published=$7, ky=$8 WHERE id=$9`,
		n.Title, n.Summary, n.Body, n.ImageURL, n.Category, n.Featured, n.Published, n.KY, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	n.ID = id
	writeJSON(w, http.StatusOK, n)
}

func (a *App) deleteNews(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "bad id")
		return
	}
	if _, err := a.db.Exec(r.Context(), `DELETE FROM news WHERE id = $1`, id); err != nil {
		writeError(w, http.StatusInternalServerError, "db error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
