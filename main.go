package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	port         = ":8080"
	allanimeAPI  = "https://api.allanime.day/api"
	allanimeBase = "https://allanime.to"
	referer      = "https://allanime.to"
	userAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/122 Safari/537.36"
)

var (
	mu        sync.RWMutex
	latestURL string
	hc        = &http.Client{Timeout: 15 * time.Second}
)

type cacheEntry struct {
	data      []byte
	expiresAt time.Time
}

type Cache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

func NewCache() *Cache {
	c := &Cache{entries: make(map[string]cacheEntry)}

	go func() {
		for range time.Tick(5 * time.Minute) {
			c.mu.Lock()
			now := time.Now()
			for k, v := range c.entries {
				if now.After(v.expiresAt) {
					delete(c.entries, k)
				}
			}
			c.mu.Unlock()
		}
	}()
	return c
}

func (c *Cache) Get(key string) ([]byte, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.entries[key]
	if !ok || time.Now().After(e.expiresAt) {
		return nil, false
	}
	return e.data, true
}

func (c *Cache) Set(key string, data []byte, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry{data: data, expiresAt: time.Now().Add(ttl)}
}

var apiCache = NewCache()

func cachedGet(url string, headers map[string]string, ttl time.Duration) ([]byte, int, error) {
	cacheKey := url
	if ttl > 0 {
		if cached, ok := apiCache.Get(cacheKey); ok {
			log.Printf("[cache HIT] %s", url[:min(80, len(url))])
			return cached, 200, nil
		}
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if ttl > 0 && resp.StatusCode == 200 {
		apiCache.Set(cacheKey, body, ttl)
		log.Printf("[cache SET ttl=%v] %s", ttl, url[:min(80, len(url))])
	}
	return body, resp.StatusCode, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type Anime struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Image string `json:"image"`
}

type Episode struct {
	Number string `json:"number"`
}

type StreamResult struct {
	URL      string `json:"url"`
	EmbedURL string `json:"embedUrl"`
	Type     string `json:"type"`
	Source   string `json:"source"`
}

func gql(query string, variables map[string]interface{}) (map[string]interface{}, error) {
	body, _ := json.Marshal(map[string]interface{}{"query": query, "variables": variables})
	req, err := http.NewRequest("POST", allanimeAPI, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result map[string]interface{}
	json.NewDecoder(resp.Body).Decode(&result)
	return result, nil
}

func jsonOK(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	json.NewEncoder(w).Encode(data)
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func cors(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	if r.Method == "OPTIONS" {
		w.WriteHeader(200)
		return true
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func fetchURL(rawURL, ref string) ([]byte, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", ref)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func searchAnime(query string) ([]Anime, error) {
	q := `query($search: SearchInput, $limit: Int, $page: Int, $translationType: VaildTranslationTypeEnumType, $countryOrigin: VaildCountryOriginEnumType) {
		shows(search: $search, limit: $limit, page: $page, translationType: $translationType, countryOrigin: $countryOrigin) {
			edges { _id name thumbnail englishName nativeName }
		}
	}`
	result, err := gql(q, map[string]interface{}{
		"search":          map[string]interface{}{"allowAdult": false, "allowUnknown": false, "query": query},
		"limit":           20,
		"page":            1,
		"translationType": "sub",
		"countryOrigin":   "ALL",
	})
	if err != nil {
		return nil, err
	}
	data, _ := result["data"].(map[string]interface{})
	shows, _ := data["shows"].(map[string]interface{})
	edges, _ := shows["edges"].([]interface{})
	var animes []Anime
	for _, e := range edges {
		em, ok := e.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := em["_id"].(string)
		name, _ := em["name"].(string)
		if name == "" {
			name, _ = em["englishName"].(string)
		}
		thumb, _ := em["thumbnail"].(string)
		if id != "" && name != "" {
			animes = append(animes, Anime{ID: id, Title: name, Image: thumb})
		}
	}
	log.Printf("[search] %q -> %d results", query, len(animes))
	return animes, nil
}

func getEpisodes(animeID, lang string) ([]Episode, error) {
	q := `query ($showId: String!) { show(_id: $showId) { availableEpisodesDetail } }`
	result, err := gql(q, map[string]interface{}{"showId": animeID})
	if err != nil {
		return nil, err
	}
	data, _ := result["data"].(map[string]interface{})
	show, _ := data["show"].(map[string]interface{})
	detail, _ := show["availableEpisodesDetail"].(map[string]interface{})
	if lang == "" {
		lang = "sub"
	}
	epList, _ := detail[lang].([]interface{})
	if len(epList) == 0 {
		if lang == "sub" {
			epList, _ = detail["dub"].([]interface{})
		} else {
			epList, _ = detail["sub"].([]interface{})
		}
	}
	var eps []Episode
	for _, ep := range epList {
		num, _ := ep.(string)
		if num != "" {
			eps = append(eps, Episode{Number: num})
		}
	}
	return eps, nil
}

func decodeURL(encoded string) string {
	if strings.HasPrefix(encoded, "https://") || strings.HasPrefix(encoded, "http://") {
		return encoded
	}
	s := encoded
	if strings.HasPrefix(s, "--") {
		s = s[2:]
	}
	if len(s)%2 != 0 || len(s) == 0 {
		return encoded
	}
	var result strings.Builder
	for i := 0; i+1 < len(s); i += 2 {
		var b byte
		if _, err := fmt.Sscanf(s[i:i+2], "%02x", &b); err == nil {
			result.WriteByte(b ^ 56)
		}
	}
	decoded := result.String()
	if strings.HasPrefix(decoded, "http") || strings.HasPrefix(decoded, "/") {
		return decoded
	}
	return encoded
}

func resolveClockURL(clockPath string) (string, bool) {
	fullURL := allanimeBase + clockPath
	log.Printf("[clock] %s", fullURL[:minInt(100, len(fullURL))])
	req, _ := http.NewRequest("GET", fullURL, nil)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", referer)
	cc := &http.Client{Timeout: 5 * time.Second}
	res, err := cc.Do(req)
	if err != nil {
		log.Printf("[clock] timeout")
		return "", false
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", false
	}
	links, ok := result["links"].([]interface{})
	if !ok || len(links) == 0 {
		return "", false
	}

	for _, l := range links {
		lm, ok := l.(map[string]interface{})
		if !ok {
			continue
		}
		link, _ := lm["link"].(string)
		if link != "" && !strings.Contains(link, "okcdn") && !strings.Contains(link, "ok.ru") {
			log.Printf("[clock] ✓ %s", link[:minInt(80, len(link))])
			return link, true
		}
	}

	log.Printf("[clock] all links are IP-locked okcdn, skipping")
	return "", false
}

func resolveMP4Upload(embedURL string) (string, bool) {
	body, err := fetchURL(embedURL, "https://www.mp4upload.com/")
	if err != nil {
		return "", false
	}
	s := string(body)

	patterns := []string{
		`"src"\s*,\s*"(https?://[^"]+)"`,
		`src:\s*"(https?://[^"]+\.mp4[^"]*)"`,
		`"file"\s*:\s*"(https?://[^"]+\.mp4[^"]*)"`,
		`player\.src\s*\(\s*"(https?://[^"]+)"`,
		`src="(https?://[^\s"]+\.mp4[^\s"]*)"`,
	}
	for _, pat := range patterns {
		re := regexp.MustCompile(pat)
		if m := re.FindStringSubmatch(s); len(m) > 1 {
			u := m[1]
			if !strings.Contains(u, "videojs") && !strings.Contains(u, ".css") && !strings.Contains(u, ".js") {
				log.Printf("[mp4upload] found via pattern: %s", u[:minInt(80, len(u))])
				return u, true
			}
		}
	}

	re := regexp.MustCompile(`https?://[^\s"'<>]+\.mp4[^\s"'<>]*`)
	for _, m := range re.FindAllString(s, -1) {
		if !strings.Contains(m, "videojs") && !strings.Contains(m, ".css") {
			return m, true
		}
	}
	return "", false
}

func resolveFast4Speed(pageURL string) (string, bool) {

	req, err := http.NewRequest("HEAD", pageURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", "https://tools.fast4speed.rsvp/")

	headClient := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {

			return nil
		},
	}
	resp, err := headClient.Do(req)
	if err == nil {
		defer resp.Body.Close()
		ct := resp.Header.Get("Content-Type")
		finalURL := resp.Request.URL.String()
		log.Printf("[fast4speed] HEAD: status=%d ct=%s final=%s", resp.StatusCode, ct, finalURL[:minInt(80, len(finalURL))])

		if strings.Contains(ct, "video") || strings.Contains(ct, "mpegurl") || strings.Contains(ct, "octet-stream") {
			return finalURL, true
		}
		if strings.Contains(finalURL, ".m3u8") || strings.Contains(finalURL, ".mp4") {
			return finalURL, true
		}

		if resp.StatusCode == 403 || resp.StatusCode == 200 {
			return finalURL, true
		}
	}

	getClient := &http.Client{Timeout: 10 * time.Second}
	req2, _ := http.NewRequest("GET", pageURL, nil)
	req2.Header.Set("User-Agent", userAgent)
	req2.Header.Set("Referer", "https://tools.fast4speed.rsvp/")
	resp2, err := getClient.Do(req2)
	if err != nil {
		log.Printf("[fast4speed] error: %v", err)
		return "", false
	}
	defer resp2.Body.Close()

	buf := make([]byte, 4096)
	n, _ := resp2.Body.Read(buf)
	s := string(buf[:n])
	ct := resp2.Header.Get("Content-Type")
	finalURL := resp2.Request.URL.String()
	log.Printf("[fast4speed] GET: ct=%s final=%s", ct, finalURL[:minInt(80, len(finalURL))])

	if strings.Contains(ct, "video") || strings.Contains(ct, "mpegurl") {
		return finalURL, true
	}
	if strings.HasPrefix(strings.TrimSpace(s), "#EXTM3U") {
		return finalURL, true
	}
	re := regexp.MustCompile(`https?://[^\s"'<>]+\.m3u8[^\s"'<>]*`)
	if m := re.FindString(s); m != "" {
		return m, true
	}
	re2 := regexp.MustCompile(`https?://[^\s"'<>]+\.mp4[^\s"'<>]*`)
	if m := re2.FindString(s); m != "" {
		return m, true
	}
	return "", false
}

func resolveHLSEmbed(embedURL string) (string, bool) {
	body, err := fetchURL(embedURL, referer)
	if err != nil {
		log.Printf("[hls-embed] fetch error: %v", err)
		return "", false
	}
	s := string(body)

	patterns := []string{
		`https?://[^\s"'<>]+\.m3u8[^\s"'<>]*`,
		`['"](https?://[^'"]+\.m3u8[^'"]*)['"]`,
		`source:\s*['"]([^'"]+\.m3u8[^'"]*)['"]`,
		`file:\s*['"]([^'"]+\.m3u8[^'"]*)['"]`,
		`src:\s*['"]([^'"]+\.m3u8[^'"]*)['"]`,
		`"hls":\s*"([^"]+)"`,
		`"stream":\s*"([^"]+)"`,
	}

	for _, pat := range patterns {
		re := regexp.MustCompile(pat)
		if m := re.FindStringSubmatch(s); len(m) > 0 {
			u := m[len(m)-1]
			if strings.HasPrefix(u, "http") && (strings.Contains(u, ".m3u8") || strings.Contains(u, "m3u8")) {
				log.Printf("[hls-embed] found: %s", u[:minInt(80, len(u))])
				return u, true
			}
		}
	}

	log.Printf("[hls-embed] no m3u8 found in %s (body len=%d)", embedURL[:minInt(50, len(embedURL))], len(s))
	return "", false
}

func getStream(animeID, epNum, lang string) (*StreamResult, error) {
	q := `query ($showId: String!, $translationType: VaildTranslationTypeEnumType!, $episodeString: String!) {
		episode(showId: $showId, translationType: $translationType, episodeString: $episodeString) {
			sourceUrls
		}
	}`
	if lang == "" {
		lang = "sub"
	}
	result, err := gql(q, map[string]interface{}{
		"showId":          animeID,
		"translationType": lang,
		"episodeString":   epNum,
	})
	if err != nil {
		return nil, err
	}
	data, _ := result["data"].(map[string]interface{})
	ep, _ := data["episode"].(map[string]interface{})
	raw, _ := ep["sourceUrls"].([]interface{})

	log.Printf("[stream] %s ep%s (%s) -> %d sources", animeID, epNum, lang, len(raw))
	if len(raw) == 0 {
		return nil, fmt.Errorf("no sources available")
	}

	type entry struct {
		raw  string
		name string
		prio int
	}

	var entries []entry
	for _, s := range raw {
		sm, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		u, _ := sm["sourceUrl"].(string)
		n, _ := sm["sourceName"].(string)
		if u == "" {
			continue
		}
		p := 99
		l := strings.ToLower(n)
		switch {
		case strings.Contains(l, "mp4upload"):
			p = 1
		case strings.Contains(l, "sl-mp4"):
			p = 2
		case strings.Contains(l, "luf-mp4"):
			p = 3
		case strings.Contains(l, "ak"):
			p = 4
		case strings.Contains(l, "hls"):
			p = 5
		case l == "s-mp4":
			p = 6
		case l == "default":
			p = 7
		case strings.Contains(l, "vid-mp4"):
			p = 8
		case l == "yt-mp4":
			p = 98
		case strings.Contains(l, "ok"):
			p = 99
		}
		entries = append(entries, entry{u, n, p})
	}

	for i := 0; i < len(entries)-1; i++ {
		for j := i + 1; j < len(entries); j++ {
			if entries[j].prio < entries[i].prio {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}

	for _, e := range entries {
		decoded := decodeURL(e.raw)
		l := strings.ToLower(e.name)
		log.Printf("[try] %s -> %s", e.name, decoded[:minInt(80, len(decoded))])

		if strings.Contains(decoded, "ok.ru") || strings.Contains(decoded, "okcdn") {
			log.Printf("[skip] IP-locked: %s", e.name)
			continue
		}
		if strings.Contains(decoded, "fast4speed") {
			log.Printf("[skip] fast4speed blocks proxy: %s", e.name)
			continue
		}
		if strings.Contains(decoded, "streamsb") || strings.Contains(decoded, "sbplay") {
			log.Printf("[skip] streamsb is ads-only: %s", e.name)
			continue
		}
		if strings.Contains(decoded, "gogo-play") || strings.Contains(decoded, "gogoanime") {
			log.Printf("[skip] gogo-play has popups: %s", e.name)
			continue
		}
		if strings.Contains(decoded, "bysekoze") {
			log.Printf("[skip] bysekoze has ads: %s", e.name)
			continue
		}
		if strings.Contains(decoded, "embtaku") {
			log.Printf("[skip] embtaku has ads: %s", e.name)
			continue
		}

		if strings.Contains(decoded, "mp4upload") {
			if u, ok := resolveMP4Upload(decoded); ok && u != "" {
				log.Printf("[mp4upload] ✓ %s", u[:minInt(80, len(u))])
				return &StreamResult{URL: u, Type: "direct", Source: e.name}, nil
			}
			continue
		}

		if (strings.Contains(l, "vid-mp4") || strings.Contains(l, "sl-mp4") || strings.Contains(l, "luf-mp4") || strings.Contains(l, "ak") || strings.Contains(l, "sw") || strings.Contains(decoded, "streamwish") || strings.Contains(decoded, "wishembed")) && strings.HasPrefix(decoded, "http") {
			log.Printf("[embed] ✓ %s: %s", e.name, decoded[:minInt(80, len(decoded))])
			return &StreamResult{URL: decoded, EmbedURL: decoded, Type: "embed", Source: e.name}, nil
		}

		if strings.Contains(l, "hls") && strings.HasPrefix(decoded, "http") {
			if u, ok := resolveHLSEmbed(decoded); ok && u != "" {
				log.Printf("[hls-embed] ✓ m3u8: %s", u[:minInt(80, len(u))])
				return &StreamResult{URL: u, Type: "direct", Source: e.name}, nil
			}

			log.Printf("[hls-embed] using as embed: %s", decoded[:minInt(80, len(decoded))])
			return &StreamResult{URL: decoded, EmbedURL: decoded, Type: "embed", Source: e.name}, nil
		}

		if strings.HasPrefix(decoded, "/apivtwo/clock") {
			if u, ok := resolveClockURL(decoded); ok && u != "" {
				log.Printf("[clock] ✓ %s", u[:minInt(80, len(u))])
				return &StreamResult{URL: u, Type: "direct", Source: e.name}, nil
			}
			continue
		}

		if strings.Contains(decoded, ".m3u8") {
			return &StreamResult{URL: decoded, Type: "direct", Source: e.name}, nil
		}
	}

	return nil, fmt.Errorf("no playable stream found")
}

func rewriteM3U8(playlist, baseURL string) string {
	base := baseURL
	if idx := strings.LastIndex(base, "/"); idx != -1 {
		base = base[:idx+1]
	}
	lines := strings.Split(playlist, "\n")
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		seg := trimmed
		if !strings.HasPrefix(seg, "http") {
			if strings.HasPrefix(seg, "/") {
				parts := strings.SplitN(baseURL, "/", 4)
				if len(parts) >= 3 {
					seg = parts[0] + "//" + parts[2] + seg
				}
			} else {
				seg = base + seg
			}
		}
		out = append(out, "http://localhost:8080/proxy?url="+strings.ReplaceAll(seg, "&", "%26"))
	}
	return strings.Join(out, "\n")
}

func handleProxy(w http.ResponseWriter, r *http.Request) {
	cors(w, r)
	if r.Method == "OPTIONS" {
		return
	}
	target := r.URL.Query().Get("url")
	if target == "" {
		jsonErr(w, 400, "missing ?url=")
		return
	}
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	req.Header.Set("User-Agent", userAgent)
	if strings.Contains(target, "okcdn.ru") || strings.Contains(target, "ok.ru") {
		req.Header.Set("Referer", "https://ok.ru/")
		req.Header.Set("Origin", "https://ok.ru")
	} else if strings.Contains(target, "mp4upload") {
		req.Header.Set("Referer", "https://www.mp4upload.com/")
	} else if strings.Contains(target, "fast4speed") {
		req.Header.Set("Referer", "https://tools.fast4speed.rsvp/")
		req.Header.Set("Origin", "https://tools.fast4speed.rsvp")

		if rng := r.Header.Get("Range"); rng != "" {
			req.Header.Set("Range", rng)
		}
	} else if strings.Contains(target, "megacloud") || strings.Contains(target, "vidcloud") ||
		strings.Contains(target, "vidstreaming") || strings.Contains(target, "hianime") ||
		strings.Contains(target, "zoro") {
		req.Header.Set("Referer", "https://hianime.to/")
		req.Header.Set("Origin", "https://hianime.to")
	} else {
		req.Header.Set("Referer", referer)
	}
	resp, err := hc.Do(req)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	bodyStr := string(body)
	ct := resp.Header.Get("Content-Type")

	w.Header().Set("Access-Control-Allow-Origin", "*")

	isM3U8 := strings.Contains(ct, "mpegurl") || strings.Contains(ct, "m3u8") ||
		strings.Contains(strings.Split(target, "?")[0], ".m3u8") ||
		strings.HasPrefix(strings.TrimSpace(bodyStr), "#EXTM3U")

	if isM3U8 {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Write([]byte(rewriteM3U8(bodyStr, target)))
		return
	}

	for _, h := range []string{"Content-Type", "Content-Range", "Accept-Ranges", "Cache-Control"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}

	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))

	currentCT := w.Header().Get("Content-Type")
	targetLower := strings.ToLower(target)
	if strings.Contains(targetLower, "mp4upload") || currentCT == "" || currentCT == "application/octet-stream" {
		w.Header().Set("Content-Type", "video/mp4")
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, bytes.NewReader(body))
}

func handleSearch(w http.ResponseWriter, r *http.Request) {
	if cors(w, r) {
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		jsonErr(w, 400, "missing ?q=")
		return
	}

	cacheKey := "search:" + strings.ToLower(strings.TrimSpace(q))
	if cached, ok := apiCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "HIT")
		w.Write(cached)
		return
	}

	results, err := searchAnime(q)
	if err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	resp := map[string]interface{}{"results": results}
	data, _ := json.Marshal(resp)
	apiCache.Set(cacheKey, data, 10*time.Minute)

	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func handleEpisodes(w http.ResponseWriter, r *http.Request) {
	if cors(w, r) {
		return
	}
	animeID := strings.TrimPrefix(r.URL.Path, "/episodes/")
	if animeID == "" {
		jsonErr(w, 400, "missing anime id")
		return
	}
	cacheKey := "episodes:" + animeID
	if cached, ok := apiCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Write(cached)
		return
	}
	eps, err := getEpisodes(animeID, "sub")
	if err != nil {
		jsonErr(w, 500, err.Error())
		return
	}
	data, _ := json.Marshal(map[string]interface{}{"episodes": eps})
	apiCache.Set(cacheKey, data, 30*time.Minute)
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func anitakuSearch(query string) (string, string, error) {

	searchURL := "https://anitaku.to/search.html?keyword=" + strings.ReplaceAll(query, " ", "+")
	body, err := fetchURL(searchURL, "https://anitaku.to")
	if err != nil {
		return "", "", err
	}
	s := string(body)

	re := regexp.MustCompile(`href="/category/([^"]+)"[^>]*title="([^"]+)"`)
	matches := re.FindAllStringSubmatch(s, 20)
	if len(matches) == 0 {
		return "", "", fmt.Errorf("no results on anitaku for %q", query)
	}

	queryLower := strings.ToLower(strings.TrimSpace(query))

	type entry struct {
		slug  string
		title string
		score int
	}
	var entries []entry
	for _, m := range matches {
		slug := m[1]
		title := m[2]
		tLower := strings.ToLower(strings.TrimSpace(title))
		score := 0

		if tLower == queryLower {
			score = 200
		} else if strings.HasPrefix(tLower, queryLower) {
			score = 150
		} else if strings.Contains(tLower, queryLower) {
			score = 100
		} else {

			qWords := strings.Fields(queryLower)
			tWords := strings.Fields(tLower)
			hits := 0
			for _, qw := range qWords {
				for _, tw := range tWords {
					if qw == tw {
						hits++
						break
					}
				}
			}
			score = hits * 20
		}

		if strings.Contains(tLower, "(dub)") && !strings.Contains(queryLower, "dub") {
			score -= 50
		}

		if strings.Contains(tLower, "special") || strings.Contains(tLower, "movie") ||
			strings.Contains(tLower, " ova") || strings.Contains(tLower, "ona") {
			score -= 60
		}

		entries = append(entries, entry{slug, title, score})
	}

	for i := 0; i < len(entries)-1; i++ {
		for j := i + 1; j < len(entries); j++ {
			if entries[j].score > entries[i].score {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}

	best := entries[0]
	log.Printf("[anitaku] best match: %s (score=%d) slug=%s", best.title, best.score, best.slug)
	return best.slug, best.title, nil
}

func anitakuEmbed(slug string, ep int) (string, error) {
	epURL := fmt.Sprintf("https://anitaku.to/%s-episode-%d", slug, ep)
	log.Printf("[anitaku] fetching: %s", epURL)
	body, err := fetchURL(epURL, "https://anitaku.to")
	if err != nil {
		return "", fmt.Errorf("fetch %s: %w", epURL, err)
	}
	s := string(body)

	if strings.Contains(s, "404") && strings.Contains(s, "Page Not Found") {
		return "", fmt.Errorf("404 for slug=%s ep=%d", slug, ep)
	}

	patterns := []string{
		`<iframe[^>]+src="(https://[^"]+)"[^>]*>`,
		`src="(//[^"]+(?:embed|player|watch)[^"]+)"`,
	}
	for _, pat := range patterns {
		re := regexp.MustCompile(pat)
		if m := re.FindStringSubmatch(s); len(m) > 1 {
			src := m[1]
			if strings.HasPrefix(src, "//") {
				src = "https:" + src
			}
			log.Printf("[anitaku] embed ✓: %s", src[:minInt(80, len(src))])
			return src, nil
		}
	}

	re3 := regexp.MustCompile(`"(https://[^"]*(?:embed|player|streaming)[^"]*)"`)
	if m := re3.FindStringSubmatch(s); len(m) > 1 {
		log.Printf("[anitaku] embed fallback: %s", m[1][:minInt(80, len(m[1]))])
		return m[1], nil
	}

	return "", fmt.Errorf("no embed found for %s ep %d (body len=%d)", slug, ep, len(s))
}

func handleAnitaku(w http.ResponseWriter, r *http.Request) {
	if cors(w, r) {
		return
	}
	query := r.URL.Query().Get("q")
	epStr := r.URL.Query().Get("ep")
	if query == "" {
		jsonErr(w, 400, "missing ?q=")
		return
	}
	ep := 1
	fmt.Sscanf(epStr, "%d", &ep)
	if ep < 1 {
		ep = 1
	}

	slug, matchedTitle, err := anitakuSearch(query)
	if err != nil {
		log.Printf("[anitaku] search error: %v", err)
		jsonErr(w, 404, err.Error())
		return
	}
	_ = matchedTitle
	embed, err := anitakuEmbed(slug, ep)
	if err != nil {
		log.Printf("[anitaku] embed error: %v", err)
		jsonErr(w, 404, err.Error())
		return
	}
	log.Printf("[anitaku] ✓ ep%d embed: %s", ep, embed[:minInt(80, len(embed))])
	jsonOK(w, map[string]interface{}{
		"url":  embed,
		"type": "embed",
		"slug": slug,
		"ep":   ep,
	})
}

func handlePlay(w http.ResponseWriter, r *http.Request) {
	if cors(w, r) {
		return
	}
	animeID := r.URL.Query().Get("id")
	epNum := r.URL.Query().Get("ep")
	lang := r.URL.Query().Get("lang")
	if animeID == "" {
		jsonErr(w, 400, "missing ?id=")
		return
	}
	if epNum == "" {
		epNum = "1"
	}
	if lang == "" {
		lang = "sub"
	}

	cacheKey := fmt.Sprintf("play:%s:ep%s:%s", animeID, epNum, lang)
	if cached, ok := apiCache.Get(cacheKey); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "HIT")
		w.Write(cached)
		return
	}

	log.Printf("[play] id=%s ep=%s lang=%s", animeID, epNum, lang)
	stream, err := getStream(animeID, epNum, lang)
	if err != nil {
		log.Printf("[ERROR] %v", err)
		jsonErr(w, 500, err.Error())
		return
	}
	mu.Lock()
	latestURL = stream.URL
	mu.Unlock()
	log.Printf("[play] ✓ %s: %s", stream.Source, stream.URL[:minInt(80, len(stream.URL))])

	data, _ := json.Marshal(stream)
	apiCache.Set(cacheKey, data, 4*time.Hour)
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	cors(w, r)
	jsonOK(w, map[string]interface{}{
		"name":    "AniVerse Stream API",
		"version": "6.0.0",
		"source":  "AllAnime GraphQL",
	})
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/cache/clear", func(w http.ResponseWriter, r *http.Request) {
		cors(w, r)
		apiCache.mu.Lock()
		count := len(apiCache.entries)
		apiCache.entries = make(map[string]cacheEntry)
		apiCache.mu.Unlock()
		jsonOK(w, map[string]interface{}{"cleared": count})
	})
	mux.HandleFunc("/cache/stats", func(w http.ResponseWriter, r *http.Request) {
		cors(w, r)
		apiCache.mu.RLock()
		count := len(apiCache.entries)
		apiCache.mu.RUnlock()
		jsonOK(w, map[string]interface{}{"entries": count})
	})
	mux.HandleFunc("/search", handleSearch)
	mux.HandleFunc("/episodes/", handleEpisodes)
	mux.HandleFunc("/play", handlePlay)
	mux.HandleFunc("/anitaku", handleAnitaku)
	mux.HandleFunc("/miruro", handleMiruro)
	mux.HandleFunc("/proxy", handleProxy)
	mux.HandleFunc("/watch", handleWatch)
	mux.HandleFunc("/app.js", handleStatic)
	mux.HandleFunc("/style.css", handleStatic)
	mux.HandleFunc("/", handleRoot)
	log.Printf("AniVerse Stream API v6.0 on http://localhost%s", port)
	log.Printf("Open your site at: http://localhost:8080/watch")
	log.Fatal(http.ListenAndServe(port, mux))
}

const miruroServiceURL = "http://localhost:8081"

var miruroServiceStarted bool

func startMiruroService() {
	if miruroServiceStarted {
		return
	}
	miruroServiceStarted = true
	go func() {
		log.Printf("[miruro-svc] starting service...")
		cmd := exec.Command("node", "miruro-service.js")
		cmd.Dir = "."
		cmd.Stdout = os.Stderr
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			log.Printf("[miruro-svc] service stopped: %v", err)
			miruroServiceStarted = false
		}
	}()

	for i := 0; i < 10; i++ {
		time.Sleep(500 * time.Millisecond)
		resp, err := http.Get(miruroServiceURL + "/health")
		if err == nil && resp.StatusCode == 200 {
			resp.Body.Close()
			log.Printf("[miruro-svc] ✓ service ready")
			return
		}
	}
	log.Printf("[miruro-svc] service may not be ready yet")
}

func handleMiruro(w http.ResponseWriter, r *http.Request) {
	if cors(w, r) {
		return
	}
	title := r.URL.Query().Get("q")
	ep := r.URL.Query().Get("ep")
	lang := r.URL.Query().Get("lang")
	alId := r.URL.Query().Get("alId")
	if title == "" {
		jsonErr(w, 400, "missing ?q=")
		return
	}
	if ep == "" {
		ep = "1"
	}
	if lang == "" {
		lang = "sub"
	}

	startMiruroService()

	log.Printf("[miruro] %s ep%s (%s) alId=%s", title, ep, lang, alId)

	serviceURL := fmt.Sprintf("%s/stream?q=%s&ep=%s&lang=%s&alId=%s",
		miruroServiceURL,
		url.QueryEscape(title),
		url.QueryEscape(ep),
		url.QueryEscape(lang),
		url.QueryEscape(alId),
	)

	miruroClient := &http.Client{Timeout: 45 * time.Second}
	resp, err := miruroClient.Get(serviceURL)
	if err != nil {
		log.Printf("[miruro] service error: %v", err)
		jsonErr(w, 500, "miruro service unavailable: "+err.Error())
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err != nil {
		jsonErr(w, 500, "parse error")
		return
	}
	if errMsg, ok := result["error"].(string); ok {
		log.Printf("[miruro] error: %s", errMsg)
		jsonErr(w, 404, errMsg)
		return
	}
	log.Printf("[miruro] ✓ %s", result["url"])
	jsonOK(w, result)
}

func handleWatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")

	htmlPath := "index.html"
	if _, err := os.Stat(htmlPath); os.IsNotExist(err) {
		htmlPath = "animestream.html"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeFile(w, r, htmlPath)
}

func handleStatic(w http.ResponseWriter, r *http.Request) {

	w.Header().Set("Access-Control-Allow-Origin", "*")
	file := r.URL.Path[1:]
	http.ServeFile(w, r, file)
}
