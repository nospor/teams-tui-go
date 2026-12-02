package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestChooseGiphyRenditionSkipsOversizedAndForeign(t *testing.T) {
	images := map[string]giphyImage{
		"downsized":    {URL: "https://media.giphy.com/media/abc/giphy-downsized.gif", Size: "1000"},
		"fixed_height": {URL: "https://media0.giphy.com/media/abc/200.gif", Size: strconv.Itoa(giphyMaxBytes + 1)},
		"original":     {URL: "https://media0.giphy.com/media/abc/giphy.gif", Size: "1000"},
		"fixed_width":  {URL: "https://example.com/200w.gif", Size: "10"},
	}
	got, err := chooseGiphyRendition(images)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://media0.giphy.com/media/abc/giphy.gif" {
		t.Fatalf("url = %q", got.URL)
	}
}

func TestChooseGiphyRenditionUsesUnknownSizeAsFallback(t *testing.T) {
	images := map[string]giphyImage{
		"downsized": {URL: "https://i.giphy.com/media/abc/giphy-downsized.gif"},
		"original":  {URL: "https://i.giphy.com/media/abc/giphy.gif"},
	}
	got, err := chooseGiphyRendition(images)
	if err != nil || got.URL != "https://i.giphy.com/media/abc/giphy.gif" {
		t.Fatalf("got %q err %v", got.URL, err)
	}
}

func TestGiphyStillURL(t *testing.T) {
	got, ok := giphyStillURL("https://media2.giphy.com/media/abc/200.gif?cid=abc")
	if !ok || got != "https://media2.giphy.com/media/abc/200_s.gif" {
		t.Fatalf("still = %q ok=%v", got, ok)
	}
	if _, ok := giphyStillURL("https://media.giphy.com/media/abc/giphy-downsized.gif"); ok {
		t.Fatal("downsized file has no still sibling")
	}
}

func TestGiphyPreviewImageBoxSitsOnTheRight(t *testing.T) {
	x, y, w, h, ok := giphyPreviewImageBox(80, 24)
	if !ok || w < 8 || h < 2 || x < 30 || y < 4 {
		t.Fatalf("box x=%d y=%d w=%d h=%d ok=%v", x, y, w, h, ok)
	}
}

func TestGiphyPreviewFollowsSelection(t *testing.T) {
	app := &App{
		Keys:        DefaultKeyMap(),
		GiphyAPIKey: "secret",
		Features:    FeatureFlags{FilePreviewInTerminal: true},
	}
	m := NewModel(app, "client", "user")
	m.app.InputMode = true
	m, _ = m.updateInternal(tea.KeyMsg{Type: tea.KeyCtrlB})
	m.giphyInput.SetValue("fine")
	m, _ = m.handleGiphyKey(tea.KeyMsg{Type: tea.KeyEnter})
	one := "https://media.giphy.com/media/aaa/200.gif"
	two := "https://media.giphy.com/media/bbb/200.gif"
	m, cmd := m.updateInternal(MsgGiphySearch{
		Request: m.app.GiphyRequest,
		Results: []GiphyGIF{{Title: "one", URL: one}, {Title: "two", URL: two}},
	})
	if !m.app.GiphyPreviewLoading || cmd == nil || m.app.GiphyPreviewURL != one {
		t.Fatalf("preview url=%q loading=%v cmd=%v", m.app.GiphyPreviewURL, m.app.GiphyPreviewLoading, cmd != nil)
	}

	m.app.GiphyPreviewLoading = false
	m.app.GiphyPreviewPath = "cached.gif"
	m, cmd = m.handleGiphyKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.app.GiphyPreviewURL != two || !m.app.GiphyPreviewLoading || m.app.GiphyPreviewPath != "" || cmd == nil {
		t.Fatalf("after move url=%q path=%q loading=%v", m.app.GiphyPreviewURL, m.app.GiphyPreviewPath, m.app.GiphyPreviewLoading)
	}

	stale := m.app.GiphyPreviewRequest
	m, _ = m.updateInternal(MsgGiphyPreview{Request: stale - 1, URL: one, Path: "old.gif"})
	if m.app.GiphyPreviewPath != "" {
		t.Fatalf("stale preview applied: %q", m.app.GiphyPreviewPath)
	}
	m, _ = m.updateInternal(MsgGiphyPreview{Request: m.app.GiphyPreviewRequest, URL: two, Path: "new.gif"})
	if m.app.GiphyPreviewPath != "new.gif" || m.app.GiphyPreviewLoading {
		t.Fatalf("path=%q loading=%v", m.app.GiphyPreviewPath, m.app.GiphyPreviewLoading)
	}

	view := m.renderGiphyPopup(80, 24)
	if strings.Contains(view, "Loading preview") {
		t.Fatal("loaded preview still says it is loading")
	}
}

func TestGiphyURLAllowed(t *testing.T) {
	if giphyURLAllowed("http://media.giphy.com/a.gif") {
		t.Fatal("http should be rejected")
	}
	if giphyURLAllowed("https://evil.com/a.gif") {
		t.Fatal("foreign host should be rejected")
	}
	if giphyURLAllowed("https://notgiphy.com/a.gif") {
		t.Fatal("suffix lookalike should be rejected")
	}
	if !giphyURLAllowed("https://media.giphy.com/a.gif") {
		t.Fatal("expected media.giphy.com")
	}
}

func TestParseGiphySearch(t *testing.T) {
	body := []byte(`{"data":[{"id":"l0MYC0LajbaPoEADu","title":"fine","images":{"downsized":{"url":"https://media.giphy.com/media/l0MYC0LajbaPoEADu/giphy-downsized.gif","size":"20"},"fixed_height":{"url":"https://media2.giphy.com/media/v1.TOKEN/l0MYC0LajbaPoEADu/200.gif?cid=abc","width":"300","height":"200","size":"20"}}},{"id":"2","title":"","images":{"original":{"url":"https://example.com/x.gif","size":"10"}}}],"meta":{"status":200,"msg":"OK"}}`)
	got, err := parseGiphySearch(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "fine" || got[0].URL != "https://media.giphy.com/media/l0MYC0LajbaPoEADu/200.gif" || got[0].Width != 300 || got[0].Height != 200 {
		t.Fatalf("results = %+v", got)
	}
}

func TestParseGiphySearchRejectsKey(t *testing.T) {
	_, err := parseGiphySearch([]byte(`{"data":[],"meta":{"status":403,"msg":"Forbidden"}}`))
	if err == nil || !strings.Contains(err.Error(), "API key") {
		t.Fatalf("err = %v", err)
	}
}

func TestRedactGiphyErr(t *testing.T) {
	err := redactGiphyErr(errors.New("Get https://api.giphy.com/v1/gifs/search?api_key=secret&q=fine: timeout"))
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
}

func TestDownloadGiphyRejectsForeignURL(t *testing.T) {
	if _, err := DownloadGiphyGIF("https://example.com/a.gif"); err == nil {
		t.Fatal("expected rejection")
	}
}

func TestSearchGiphy(t *testing.T) {
	var sawKey, sawQuery, sawRating bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey = r.URL.Query().Get("api_key") == "secret"
		sawQuery = r.URL.Query().Get("q") == "fine"
		sawRating = r.URL.Query().Get("rating") == "pg-13"
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"abc","title":"fine","images":{"fixed_height":{"url":"https://media.giphy.com/media/abc/200.gif","size":"20"}}}],"meta":{"status":200,"msg":"OK"}}`))
	}))
	defer srv.Close()

	old := giphySearchURL
	giphySearchURL = srv.URL
	t.Cleanup(func() { giphySearchURL = old })

	got, err := SearchGiphy("secret", "fine")
	if err != nil {
		t.Fatal(err)
	}
	if !sawKey || !sawQuery || !sawRating {
		t.Fatalf("request key=%v query=%v rating=%v", sawKey, sawQuery, sawRating)
	}
	if len(got) != 1 || got[0].Title != "fine" {
		t.Fatalf("results = %+v", got)
	}
	if strings.Contains(errString(err), "secret") {
		t.Fatal("key leaked")
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestGraphHostedImageConvertsGIFToPNG(t *testing.T) {
	var buf bytes.Buffer
	frame := image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White})
	if err := gif.Encode(&buf, frame, nil); err != nil {
		t.Fatal(err)
	}
	raw := PastedImage{Bytes: buf.Bytes(), ContentType: "image/gif"}
	_, _, hosted, _, err := formatMessageBodyWithImagesAndFiles("[Image 1]", nil, []PastedImage{raw}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosted) != 1 || hosted[0]["contentType"] != "image/png" {
		t.Fatalf("hosted = %#v", hosted)
	}
	decoded, err := base64.StdEncoding.DecodeString(hosted[0]["contentBytes"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(decoded, []byte("\x89PNG")) {
		t.Fatalf("payload is not a PNG: %q", decoded[:6])
	}
}

func TestGiphyShortcutRequiresKey(t *testing.T) {
	app := &App{Keys: DefaultKeyMap()}
	m := NewModel(app, "client", "user")
	m.app.InputMode = true
	m.textarea.Focus()

	m, _ = m.updateInternal(tea.KeyMsg{Type: tea.KeyCtrlB})
	if m.app.GiphyPopupMode {
		t.Fatal("popup opened without a key")
	}
	if !strings.Contains(m.app.Status, "GIPHY_API_KEY") || !strings.Contains(m.app.Status, "restart") {
		t.Fatalf("status = %q", m.app.Status)
	}
	if strings.Contains(m.textarea.Value(), "\x02") || strings.Contains(m.textarea.Value(), "ctrl") {
		t.Fatalf("composer absorbed the shortcut: %q", m.textarea.Value())
	}
}

func TestGiphyShortcutOpensAndAttaches(t *testing.T) {
	app := &App{Keys: DefaultKeyMap(), GiphyAPIKey: "secret"}
	m := NewModel(app, "client", "user")
	m.app.InputMode = true

	m, cmd := m.updateInternal(tea.KeyMsg{Type: tea.KeyCtrlB})
	if !m.app.GiphyPopupMode || !m.app.GiphyInputMode {
		t.Fatal("popup did not open")
	}
	if cmd == nil {
		t.Fatal("expected focus command")
	}
	if m.giphyInput.Value() != "" {
		t.Fatalf("query = %q", m.giphyInput.Value())
	}

	m.giphyInput.SetValue("fine")
	m, cmd = m.handleGiphyKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.app.GiphyInputMode || m.app.GiphyQuery != "fine" || !m.app.GiphyLoading || cmd == nil {
		t.Fatalf("search did not start: mode=%v query=%q loading=%v", m.app.GiphyInputMode, m.app.GiphyQuery, m.app.GiphyLoading)
	}

	m, _ = m.updateInternal(MsgGiphySearch{
		Request: m.app.GiphyRequest,
		Query:   "fine",
		Results: []GiphyGIF{{ID: "1", Title: "fine", URL: "https://media.giphy.com/fine.gif"}},
	})
	if m.app.GiphyLoading || len(m.app.GiphyResults) != 1 {
		t.Fatalf("results = %+v loading=%v", m.app.GiphyResults, m.app.GiphyLoading)
	}

	stale := m
	stale.app.GiphyLoading = true
	stale, _ = stale.updateInternal(MsgGiphySearch{Request: m.app.GiphyRequest - 1, Results: []GiphyGIF{{Title: "old"}}})
	if len(stale.app.GiphyResults) != 1 || stale.app.GiphyResults[0].Title != "fine" {
		t.Fatalf("stale search replaced results: %+v", stale.app.GiphyResults)
	}
	m.app.GiphyLoading = false

	m, _ = m.handleGiphyKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.app.GiphyPopupMode {
		t.Fatal("popup should close after attach")
	}
	if len(m.app.ComposedImages) != 1 || m.app.ComposedImages[0].RemoteURL != "https://media.giphy.com/fine.gif" {
		t.Fatalf("images = %+v", m.app.ComposedImages)
	}
	if m.textarea.Value() != "[Image 1]" {
		t.Fatalf("draft = %q", m.textarea.Value())
	}
	body, _, hosted, _, err := formatMessageBodyWithImagesAndFiles(m.textarea.Value(), nil, m.app.ComposedImages, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	html, _ := body["content"].(string)
	if !strings.Contains(html, `itemtype="http://schema.skype.com/Giphy"`) || !strings.Contains(html, "https://media.giphy.com/fine.gif") {
		t.Fatalf("html = %q", html)
	}
	if len(hosted) != 0 {
		t.Fatalf("Giphy GIF should not be uploaded, hosted = %#v", hosted)
	}
	if !strings.Contains(m.app.Status, "GIF attached") {
		t.Fatalf("status = %q", m.app.Status)
	}
}

func TestGiphyEditQueryDoesNotInsertSlash(t *testing.T) {
	app := &App{Keys: DefaultKeyMap(), GiphyAPIKey: "secret"}
	m := NewModel(app, "client", "user")
	m.app.InputMode = true
	m.app.GiphyPopupMode = true
	m.app.GiphyInputMode = false
	m.app.GiphyResults = []GiphyGIF{{ID: "1", Title: "fine", URL: "https://media.giphy.com/fine.gif"}}
	m.giphyInput.SetValue("fine")

	m, _ = m.updateInternal(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if !m.app.GiphyInputMode {
		t.Fatal("expected the search field")
	}
	if m.giphyInput.Value() != "fine" {
		t.Fatalf("query = %q", m.giphyInput.Value())
	}
}
