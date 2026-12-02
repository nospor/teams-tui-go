package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"image/gif"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const (
	giphyRating      = "pg-13"
	giphyResultLimit = 20
	giphyQueryMax    = 50
	giphyMaxBytes    = 4 * 1024 * 1024
)

// giphySearchURL is the GIF search endpoint. Tests replace it with a local server.
var giphySearchURL = "https://api.giphy.com/v1/gifs/search"

// GiphyGIF is one search hit. URL is the public GIF file Teams embeds.
type GiphyGIF struct {
	ID     string
	Title  string
	URL    string
	Width  int
	Height int
}

// MsgGiphySearch is the result of a Giphy search. Request ignores a response
// from a search the user has since replaced or cancelled.
type MsgGiphySearch struct {
	Request int
	Query   string
	Results []GiphyGIF
	Err     error
}

var giphyClient = &http.Client{
	Timeout: 20 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !giphyURLAllowed(req.URL.String()) {
			return errors.New("redirect left Giphy")
		}
		return nil
	},
}

// Teams shows a still and, on play, loads the matching video. Those siblings
// exist for giphy.gif, 200.gif, and 200w.gif. They do not exist for
// giphy-downsized.gif, so that rendition stays a still picture.
var giphyRenditionOrder = []string{
	"fixed_height",
	"fixed_width",
	"original",
	"fixed_height_small",
}

var (
	giphyPlayableFile = regexp.MustCompile(`(?i)/(giphy|\d+w?)\.gif$`)
	giphyIDPattern    = regexp.MustCompile(`^[A-Za-z0-9]+$`)
)

type giphyImage struct {
	URL    string `json:"url"`
	Size   string `json:"size"`
	Width  string `json:"width"`
	Height string `json:"height"`
}

var giphyKeyInError = regexp.MustCompile(`api_key=[^&\s"]+`)

func redactGiphyErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(giphyKeyInError.ReplaceAllString(err.Error(), "api_key=redacted"))
}

func giphyURLAllowed(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "giphy.com" || strings.HasSuffix(host, ".giphy.com")
}

func parseGiphySize(size string) (int, bool) {
	size = strings.TrimSpace(size)
	if size == "" {
		return 0, false
	}
	n, err := strconv.Atoi(size)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// giphyPlayableName is the file Teams can turn into a still (*_s.gif) and a
// video (*.mp4): giphy.gif, 200.gif, or 200w.gif. Query strings are ignored.
func giphyPlayableName(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !giphyURLAllowed(raw) {
		return "", false
	}
	m := giphyPlayableFile.FindStringSubmatch(u.EscapedPath())
	if m == nil {
		return "", false
	}
	return strings.ToLower(m[1]) + ".gif", true
}

// canonicalGiphyMediaURL is the stable media.giphy.com path for a GIF id.
// Teams derives the still and the video from that path.
func canonicalGiphyMediaURL(id, file string) (string, bool) {
	if !giphyIDPattern.MatchString(id) || !giphyPlayableFile.MatchString("/"+file) {
		return "", false
	}
	return "https://media.giphy.com/media/" + id + "/" + file, true
}

// chooseGiphyRendition picks the first preferred GIF whose file name Teams can
// play, on a Giphy host, and at most 4MB when the size is known.
func chooseGiphyRendition(images map[string]giphyImage) (giphyImage, error) {
	var unknown giphyImage
	var haveUnknown bool
	for _, name := range giphyRenditionOrder {
		img, ok := images[name]
		if !ok {
			continue
		}
		if _, playable := giphyPlayableName(img.URL); !playable {
			continue
		}
		size, known := parseGiphySize(img.Size)
		if known && size > giphyMaxBytes {
			continue
		}
		if known {
			return img, nil
		}
		if !haveUnknown {
			unknown = img
			haveUnknown = true
		}
	}
	if haveUnknown {
		return unknown, nil
	}
	return giphyImage{}, errors.New("no GIF under 4MB")
}

func clipGiphyQuery(query string) string {
	query = strings.TrimSpace(query)
	runes := []rune(query)
	if len(runes) > giphyQueryMax {
		query = string(runes[:giphyQueryMax])
	}
	return query
}

type giphySearchResponse struct {
	Data []struct {
		ID     string                `json:"id"`
		Title  string                `json:"title"`
		Images map[string]giphyImage `json:"images"`
	} `json:"data"`
	Meta struct {
		Status int    `json:"status"`
		Msg    string `json:"msg"`
	} `json:"meta"`
}

func parseGiphySearch(body []byte) ([]GiphyGIF, error) {
	var payload giphySearchResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, errors.New("could not read Giphy response")
	}
	if payload.Meta.Status != 0 && payload.Meta.Status != http.StatusOK {
		return nil, giphyStatusError(payload.Meta.Status)
	}
	out := make([]GiphyGIF, 0, len(payload.Data))
	for _, item := range payload.Data {
		rendition, err := chooseGiphyRendition(item.Images)
		if err != nil {
			continue
		}
		file, ok := giphyPlayableName(rendition.URL)
		if !ok {
			continue
		}
		media, ok := canonicalGiphyMediaURL(item.ID, file)
		if !ok {
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = "GIF"
		}
		width, _ := parseGiphySize(rendition.Width)
		height, _ := parseGiphySize(rendition.Height)
		out = append(out, GiphyGIF{
			ID: item.ID, Title: title, URL: media,
			Width: width, Height: height,
		})
	}
	return out, nil
}

func giphyStatusError(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("Giphy rejected the API key")
	case http.StatusTooManyRequests:
		return errors.New("Giphy rate limit reached")
	default:
		return fmt.Errorf("Giphy search failed (%d)", status)
	}
}

// SearchGiphy queries the Giphy GIF search endpoint.
func SearchGiphy(apiKey, query string) ([]GiphyGIF, error) {
	query = clipGiphyQuery(query)
	if query == "" {
		return nil, errors.New("empty search")
	}
	q := url.Values{}
	q.Set("api_key", apiKey)
	q.Set("q", query)
	q.Set("limit", strconv.Itoa(giphyResultLimit))
	q.Set("rating", giphyRating)
	q.Set("lang", "en")
	req, err := http.NewRequest(http.MethodGet, giphySearchURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	req.Header.Set("User-Agent", "teams-tui-go")
	resp, err := giphyClient.Do(req)
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, giphyStatusError(resp.StatusCode)
	}
	return parseGiphySearch(body)
}

func isGIF(data []byte) bool {
	return len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a")
}

// gifFirstFramePNG renders the first frame of a GIF as a PNG.
// Teams hosted images accept image/png, image/jpeg, and image/jpg, and reject image/gif.
func gifFirstFramePNG(data []byte) ([]byte, error) {
	frame, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("could not read GIF")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, frame); err != nil {
		return nil, errors.New("could not convert GIF to PNG")
	}
	return buf.Bytes(), nil
}

// graphHostedImage returns bytes Teams will accept as inline hosted content.
func graphHostedImage(img PastedImage) (PastedImage, error) {
	if !isGIF(img.Bytes) && !strings.EqualFold(img.ContentType, "image/gif") {
		return img, nil
	}
	pngBytes, err := gifFirstFramePNG(img.Bytes)
	if err != nil {
		return PastedImage{}, fmt.Errorf("Teams cannot embed a GIF inline: %w", err)
	}
	img.Bytes = pngBytes
	img.ContentType = "image/png"
	return img, nil
}

const (
	giphyItemType  = "http://schema.skype.com/Giphy"
	giphyMaxHeight = 250
)

// giphyMessageHTML is the img tag Teams uses to play a Giphy GIF.
// Hosted content cannot be image/gif, so the message points at the public file.
func giphyMessageHTML(img PastedImage) (string, bool) {
	raw := strings.TrimSpace(img.RemoteURL)
	if !giphyURLAllowed(raw) {
		return "", false
	}
	w, h := img.RemoteWidth, img.RemoteHeight
	if h > giphyMaxHeight && w > 0 {
		w = w * giphyMaxHeight / h
		if w < 1 {
			w = 1
		}
		h = giphyMaxHeight
	}
	alt := strings.TrimSpace(img.RemoteAlt)
	if alt == "" {
		alt = "GIF"
	}
	var b strings.Builder
	b.WriteString(`<img src="`)
	b.WriteString(stdhtml.EscapeString(raw))
	b.WriteByte('"')
	if w > 0 && h > 0 {
		fmt.Fprintf(&b, ` width="%d" height="%d"`, w, h)
	}
	b.WriteString(` alt="`)
	b.WriteString(stdhtml.EscapeString(alt))
	b.WriteString(`" itemtype="`)
	b.WriteString(giphyItemType)
	b.WriteString(`">`)
	return b.String(), true
}

// DownloadGiphyGIF fetches a GIF from a Giphy host and rejects anything over 4MB
// or that is not a GIF.
func DownloadGiphyGIF(rawURL string) ([]byte, error) {
	if !giphyURLAllowed(rawURL) {
		return nil, errors.New("refusing a non-Giphy URL")
	}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	req.Header.Set("User-Agent", "teams-tui-go")
	resp, err := giphyClient.Do(req)
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GIF download failed (%d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, giphyMaxBytes+1))
	if err != nil {
		return nil, redactGiphyErr(err)
	}
	if len(data) > giphyMaxBytes {
		return nil, errors.New("GIF is larger than 4MB")
	}
	if !isGIF(data) {
		return nil, errors.New("download was not a GIF")
	}
	return data, nil
}

// MsgGiphyPreview is the cached still frame for the selected search result.
type MsgGiphyPreview struct {
	Request int
	URL     string
	Path    string
	Err     error
}

// giphyStillURL is the single-frame sibling Teams and the preview use.
// https://media.giphy.com/media/id/200.gif becomes .../200_s.gif.
func giphyStillURL(media string) (string, bool) {
	file, ok := giphyPlayableName(media)
	if !ok || !strings.HasSuffix(file, ".gif") {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(media))
	if err != nil {
		return "", false
	}
	idx := strings.LastIndex(u.Path, "/")
	if idx < 0 {
		return "", false
	}
	u.Path = u.Path[:idx+1] + strings.TrimSuffix(file, ".gif") + "_s.gif"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), giphyURLAllowed(u.String())
}

func giphyPreviewCachePath(stillURL string) (string, error) {
	dir, err := GetCacheDir()
	if err != nil {
		return "", err
	}
	previews := filepath.Join(dir, "giphy-previews")
	if err := os.MkdirAll(previews, 0o700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(stillURL))
	return filepath.Join(previews, hex.EncodeToString(sum[:])+".gif"), nil
}

func downloadGiphyPreviewCmd(mediaURL string, request int) tea.Cmd {
	return func() tea.Msg {
		still, ok := giphyStillURL(mediaURL)
		if !ok {
			return MsgGiphyPreview{Request: request, URL: mediaURL, Err: errors.New("no preview")}
		}
		path, err := giphyPreviewCachePath(still)
		if err != nil {
			return MsgGiphyPreview{Request: request, URL: mediaURL, Err: err}
		}
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			return MsgGiphyPreview{Request: request, URL: mediaURL, Path: path}
		}
		data, err := DownloadGiphyGIF(still)
		if err != nil {
			data, err = DownloadGiphyGIF(mediaURL)
			if err != nil {
				return MsgGiphyPreview{Request: request, URL: mediaURL, Err: err}
			}
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return MsgGiphyPreview{Request: request, URL: mediaURL, Err: errors.New("could not store preview")}
		}
		return MsgGiphyPreview{Request: request, URL: mediaURL, Path: path}
	}
}

func searchGiphyCmd(apiKey, query string, request int) tea.Cmd {
	return func() tea.Msg {
		results, err := SearchGiphy(apiKey, query)
		return MsgGiphySearch{Request: request, Query: query, Results: results, Err: err}
	}
}

func (m Model) openGiphyPopup() (Model, tea.Cmd) {
	if strings.TrimSpace(m.app.GiphyAPIKey) == "" {
		m.app.SetStatus("Set GIPHY_API_KEY in the .env next to config.json, then restart", 5*time.Second)
		m.app.SkipTextareaUpdate = true
		return m, nil
	}
	m.app.MentionPopupMode = false
	m.app.MentionSuggestions = nil
	m.app.GiphyPopupMode = true
	m.app.GiphyInputMode = true
	m.app.GiphyQuery = ""
	m.app.GiphyResults = nil
	m.app.GiphySelectedIndex = 0
	m.app.GiphyScrollOffset = 0
	m.app.GiphyLoading = false
	m.app.GiphyDownloading = false
	m.app.GiphyError = ""
	m.app.GiphyRequest++
	m.resetGiphyPreview()
	m.giphyInput.SetValue("")
	m.giphyInput.Placeholder = "Search GIFs..."
	m.app.SkipTextareaUpdate = true
	m.app.SkipGiphyInputUpdate = true
	return m, m.giphyInput.Focus()
}

func (m Model) closeGiphyPopup() (Model, tea.Cmd) {
	m.app.GiphyPopupMode = false
	m.app.GiphyInputMode = false
	m.app.GiphyLoading = false
	m.app.GiphyDownloading = false
	m.app.GiphyRequest++
	m.resetGiphyPreview()
	m.giphyInput.Blur()
	var cmd tea.Cmd
	if m.app.InputMode {
		cmd = m.textarea.Focus()
	}
	return m, tea.Batch(cmd, clearKittyImagesCmd())
}

func (m Model) resetGiphyPreview() {
	m.app.GiphyPreviewURL = ""
	m.app.GiphyPreviewPath = ""
	m.app.GiphyPreviewError = ""
	m.app.GiphyPreviewLoading = false
	m.app.GiphyPreviewRequest++
}

// loadGiphyPreview fetches the selected GIF's still frame when terminal image
// preview is enabled. A preview already in flight or on screen for that GIF is kept.
func (m Model) loadGiphyPreview() (Model, tea.Cmd) {
	if !m.app.Features.FilePreviewInTerminal || !m.app.GiphyPopupMode || m.app.GiphyInputMode {
		return m, nil
	}
	if m.app.GiphySelectedIndex < 0 || m.app.GiphySelectedIndex >= len(m.app.GiphyResults) {
		return m, nil
	}
	gif := m.app.GiphyResults[m.app.GiphySelectedIndex]
	if strings.TrimSpace(gif.URL) == "" {
		return m, nil
	}
	if gif.URL == m.app.GiphyPreviewURL && (m.app.GiphyPreviewPath != "" || m.app.GiphyPreviewLoading) {
		return m, nil
	}
	m.app.GiphyPreviewURL = gif.URL
	m.app.GiphyPreviewPath = ""
	m.app.GiphyPreviewError = ""
	m.app.GiphyPreviewLoading = true
	m.app.GiphyPreviewRequest++
	return m, tea.Batch(
		downloadGiphyPreviewCmd(gif.URL, m.app.GiphyPreviewRequest),
		clearKittyImagesCmd(),
	)
}

func (m Model) insertGiphyGIF(gif GiphyGIF) Model {
	m.app.ComposedImages = append(m.app.ComposedImages, PastedImage{
		ContentType:  "image/gif",
		RemoteURL:    gif.URL,
		RemoteWidth:  gif.Width,
		RemoteHeight: gif.Height,
		RemoteAlt:    gif.Title,
	})
	n := len(m.app.EditingInlineImageURLs) + len(m.app.ComposedImages)
	m.textarea.InsertString(fmt.Sprintf("[Image %d]", n))
	m.app.InputBuffer = m.textarea.Value()
	m.app.SkipTextareaUpdate = true
	return m
}

func (m Model) insertComposedImage(data []byte, contentType string) Model {
	m.app.ComposedImages = append(m.app.ComposedImages, PastedImage{
		Bytes:       data,
		ContentType: contentType,
	})
	n := len(m.app.EditingInlineImageURLs) + len(m.app.ComposedImages)
	m.textarea.InsertString(fmt.Sprintf("[Image %d]", n))
	m.app.InputBuffer = m.textarea.Value()
	m.app.SkipTextareaUpdate = true
	return m
}

func (m Model) handleGiphyKey(msg tea.KeyMsg) (Model, tea.Cmd) {
	if m.app.GiphyInputMode {
		k := m.app.Keys.GiphyInput
		switch {
		case pressed(msg, k.Cancel):
			return m.closeGiphyPopup()
		case pressed(msg, k.Submit):
			query := clipGiphyQuery(m.giphyInput.Value())
			if query == "" {
				return m, nil
			}
			m.app.GiphyInputMode = false
			m.app.GiphyQuery = query
			m.app.GiphyLoading = true
			m.app.GiphyDownloading = false
			m.app.GiphyError = ""
			m.app.GiphyResults = nil
			m.app.GiphySelectedIndex = 0
			m.app.GiphyScrollOffset = 0
			m.app.GiphyRequest++
			m.resetGiphyPreview()
			m.giphyInput.Blur()
			return m, tea.Batch(
				searchGiphyCmd(m.app.GiphyAPIKey, query, m.app.GiphyRequest),
				clearKittyImagesCmd(),
			)
		}
		return m, nil
	}

	k := m.app.Keys.GiphyResults
	switch {
	case pressed(msg, k.Close):
		return m.closeGiphyPopup()
	case pressed(msg, k.EditQuery):
		m.app.GiphyInputMode = true
		m.app.GiphyError = ""
		m.app.SkipGiphyInputUpdate = true
		return m, m.giphyInput.Focus()
	case pressed(msg, k.Next):
		if len(m.app.GiphyResults) > 0 && !m.app.GiphyLoading {
			m.app.GiphySelectedIndex++
			if m.app.GiphySelectedIndex >= len(m.app.GiphyResults) {
				m.app.GiphySelectedIndex = 0
			}
			m.clampGiphyScroll(giphyVisibleRows)
		}
		return m.loadGiphyPreview()
	case pressed(msg, k.Prev):
		if len(m.app.GiphyResults) > 0 && !m.app.GiphyLoading {
			m.app.GiphySelectedIndex--
			if m.app.GiphySelectedIndex < 0 {
				m.app.GiphySelectedIndex = len(m.app.GiphyResults) - 1
			}
			m.clampGiphyScroll(giphyVisibleRows)
		}
		return m.loadGiphyPreview()
	case pressed(msg, k.Select):
		if m.app.GiphyLoading || m.app.GiphyDownloading {
			return m, nil
		}
		if m.app.GiphySelectedIndex < 0 || m.app.GiphySelectedIndex >= len(m.app.GiphyResults) {
			return m, nil
		}
		gif := m.app.GiphyResults[m.app.GiphySelectedIndex]
		m = m.insertGiphyGIF(gif)
		m, cmd := m.closeGiphyPopup()
		m.app.SetStatus("GIF attached", 3*time.Second)
		m.app.SkipTextareaUpdate = true
		return m, cmd
	}
	return m, nil
}

const giphyVisibleRows = 10

func (m Model) clampGiphyScroll(visible int) {
	if visible < 1 {
		visible = 1
	}
	if m.app.GiphySelectedIndex < m.app.GiphyScrollOffset {
		m.app.GiphyScrollOffset = m.app.GiphySelectedIndex
	}
	if m.app.GiphySelectedIndex >= m.app.GiphyScrollOffset+visible {
		m.app.GiphyScrollOffset = m.app.GiphySelectedIndex - visible + 1
	}
	if m.app.GiphyScrollOffset < 0 {
		m.app.GiphyScrollOffset = 0
	}
}

func giphyDisplayTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return "GIF"
	}
	return title
}

// giphyPopupSize is the outer content size passed to the popup style.
// The drawn box is two cells larger because the border sits outside that size.
func giphyPopupSize(termW, termH int) (int, int) {
	popupW := termW * 70 / 100
	popupH := termH * 70 / 100
	if popupW < 48 {
		popupW = 48
	}
	if popupH < 14 {
		popupH = 14
	}
	if maxW := termW - 2; maxW > 0 && popupW > maxW {
		popupW = maxW
	}
	if maxH := termH - 2; maxH > 0 && popupH > maxH {
		popupH = maxH
	}
	return popupW, popupH
}

// giphyPreviewColumns splits the popup content into the result list and the
// preview. previewW includes the preview panel's own border.
func giphyPreviewColumns(popupW int) (listW, previewW int, ok bool) {
	contentW := popupW - 4
	if contentW < 56 {
		return contentW, 0, false
	}
	previewW = contentW * 42 / 100
	if previewW < 18 {
		previewW = 18
	}
	if previewW > 36 {
		previewW = 36
	}
	listW = contentW - previewW - 1
	if listW < 24 {
		return contentW, 0, false
	}
	return listW, previewW, true
}

// giphyPreviewImageBox is the cell rectangle for the selected GIF, relative to
// the top-left cell of the drawn popup. Width and height are the style sizes.
func giphyPreviewImageBox(popupW, popupH int) (x, y, w, h int, ok bool) {
	_, previewW, show := giphyPreviewColumns(popupW)
	if !show {
		return 0, 0, 0, 0, false
	}
	visible := popupH - 8
	if visible < 4 {
		return 0, 0, 0, 0, false
	}
	if visible > giphyVisibleRows {
		visible = giphyVisibleRows
	}
	listW, _, _ := giphyPreviewColumns(popupW)
	// Border, padding, title, search, blank line, then the preview panel border.
	x = 3 + listW + 2
	y = 6
	w = previewW - 2
	h = visible - 2
	if w < 4 || h < 2 {
		return 0, 0, 0, 0, false
	}
	return x, y, w, h, true
}

func (m Model) renderGiphyPopup(w, h int) string {
	title := lipgloss.NewStyle().Foreground(colCyan).Bold(true).Render("GIPHY")
	dim := lipgloss.NewStyle().Foreground(colDimGray)
	in := m.app.Keys.GiphyInput
	res := m.app.Keys.GiphyResults

	m.giphyInput.Width = w - 6
	if m.giphyInput.Width < 10 {
		m.giphyInput.Width = 10
	}
	prompt := m.giphyInput.View()

	var body []string
	switch {
	case m.app.GiphyLoading:
		body = append(body, "Searching...")
	case m.app.GiphyDownloading:
		body = append(body, "Downloading GIF...")
	case len(m.app.GiphyResults) == 0:
		if m.app.GiphyError != "" {
			body = append(body, lipgloss.NewStyle().Foreground(colRed).Render(m.app.GiphyError))
		} else if m.app.GiphyQuery == "" {
			body = append(body, dim.Render(fmt.Sprintf("Type a search and press %s.", FormatKeys(in.Submit, "/"))))
		} else {
			body = append(body, dim.Render("No GIFs found."))
		}
	default:
		visible := h - 8
		if visible < 3 {
			visible = 3
		}
		if visible > giphyVisibleRows {
			visible = giphyVisibleRows
		}
		m.clampGiphyScroll(visible)
		end := m.app.GiphyScrollOffset + visible
		if end > len(m.app.GiphyResults) {
			end = len(m.app.GiphyResults)
		}
		listW, previewW, showPreview := giphyPreviewColumns(w)
		if !m.app.Features.FilePreviewInTerminal || visible < 4 {
			showPreview = false
			listW = w - 4
		}
		for i := m.app.GiphyScrollOffset; i < end; i++ {
			label := fmt.Sprintf("%2d  %s", i+1, giphyDisplayTitle(m.app.GiphyResults[i].Title))
			if i == m.app.GiphySelectedIndex {
				label = lipgloss.NewStyle().
					Background(colDarkGray).
					Foreground(colGreen).
					Bold(true).
					Render("> " + label)
			} else {
				label = "  " + label
			}
			body = append(body, fitLine(label, listW))
		}
		if m.app.GiphyError != "" {
			body = append(body, lipgloss.NewStyle().Foreground(colRed).Render(m.app.GiphyError))
		}
		if showPreview {
			for len(body) < visible {
				body = append(body, "")
			}
			if len(body) > visible {
				body = body[:visible]
			}
			note := "Loading preview…"
			if m.app.GiphyPreviewPath != "" {
				note = ""
			} else if m.app.GiphyPreviewError != "" {
				note = m.app.GiphyPreviewError
			}
			panel := lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colGreen).
				Width(previewW-2).
				Height(visible-2).
				Align(lipgloss.Center, lipgloss.Center).
				Render(dim.Render(note))
			list := lipgloss.NewStyle().Width(listW).Render(strings.Join(body, "\n"))
			body = []string{lipgloss.JoinHorizontal(lipgloss.Top, list, " ", panel)}
		}
	}

	var footer string
	if m.app.GiphyInputMode {
		footer = fmt.Sprintf("%s: search • %s: cancel • Powered by GIPHY",
			FormatKeys(in.Submit, "/"),
			FormatKeys(in.Cancel, "/"),
		)
	} else {
		footer = fmt.Sprintf("%s: move • %s: insert • %s: edit search • %s: cancel • Powered by GIPHY",
			slashKeys(res.Prev, res.Next),
			FormatKeys(res.Select, "/"),
			FormatKeys(res.EditQuery, "/"),
			FormatKeys(res.Close, "/"),
		)
	}

	lines := []string{title, prompt, ""}
	lines = append(lines, body...)
	lines = append(lines, "", dim.Italic(true).Render(footer))

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colGreen).
		Padding(1, 2).
		Width(w).Height(h).
		Render(strings.Join(lines, "\n"))
}
