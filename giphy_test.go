package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
	m, cmd = m.updateInternal(MsgGiphyPreview{Request: m.app.GiphyPreviewRequest, URL: two, Path: "new.gif"})
	if m.app.GiphyPreviewPath != "new.gif" || m.app.GiphyPreviewLoading || cmd == nil {
		t.Fatalf("path=%q loading=%v cmd=%v", m.app.GiphyPreviewPath, m.app.GiphyPreviewLoading, cmd != nil)
	}

	view := m.renderGiphyPopup(80, 24)
	if strings.Contains(view, "Loading preview") {
		t.Fatal("loaded preview still says it is loading")
	}
}

func TestCompositeGIFFramesHonoursDisposal(t *testing.T) {
	pal := color.Palette{
		color.Transparent,
		color.RGBA{R: 255, A: 255},
		color.RGBA{B: 255, A: 255},
		color.RGBA{G: 255, A: 255},
	}
	full := func(idx uint8) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, 2, 1), pal)
		p.SetColorIndex(0, 0, idx)
		p.SetColorIndex(1, 0, idx)
		return p
	}
	right := func(idx uint8) *image.Paletted {
		p := image.NewPaletted(image.Rect(1, 0, 2, 1), pal)
		p.SetColorIndex(1, 0, idx)
		return p
	}
	g := &gif.GIF{
		Image:           []*image.Paletted{full(1), right(2), right(3)},
		Delay:           []int{5, 0, 8},
		Disposal:        []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
		Config:          image.Config{Width: 2, Height: 1, ColorModel: pal},
		BackgroundIndex: 0,
	}
	frames := compositeGIFFrames(g)
	if len(frames) != 3 {
		t.Fatalf("frames = %d", len(frames))
	}
	if c := frames[0].RGBAAt(0, 0); c.R != 255 || c.B != 0 {
		t.Fatalf("frame0 left = %+v", c)
	}
	if c := frames[1].RGBAAt(0, 0); c.R != 255 {
		t.Fatalf("frame1 left = %+v", c)
	}
	if c := frames[1].RGBAAt(1, 0); c.B != 255 {
		t.Fatalf("frame1 right = %+v", c)
	}
	if c := frames[2].RGBAAt(0, 0); c.R != 255 || c.G != 0 {
		t.Fatalf("frame2 left = %+v", c)
	}
	if c := frames[2].RGBAAt(1, 0); c.G != 255 {
		t.Fatalf("frame2 right = %+v", c)
	}

	cleared := &gif.GIF{
		Image:           []*image.Paletted{full(1), right(2)},
		Disposal:        []byte{gif.DisposalBackground, gif.DisposalNone},
		Config:          image.Config{Width: 2, Height: 1, ColorModel: pal},
		BackgroundIndex: 0,
	}
	frames = compositeGIFFrames(cleared)
	if c := frames[1].RGBAAt(0, 0); c.A != 0 {
		t.Fatalf("background disposal left = %+v", c)
	}
	if c := frames[1].RGBAAt(1, 0); c.B != 255 {
		t.Fatalf("background disposal right = %+v", c)
	}

	delays := gifFrameDelays(g)
	if delays[0] != 50*time.Millisecond || delays[1] != 100*time.Millisecond || delays[2] != 80*time.Millisecond {
		t.Fatalf("delays = %v", delays)
	}
}

func TestBuildGiphyAnimationFrames(t *testing.T) {
	pal := color.Palette{color.Black, color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	f0 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	f1 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			f0.SetColorIndex(x, y, 1)
			f1.SetColorIndex(x, y, 2)
		}
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image:  []*image.Paletted{f0, f1},
		Delay:  []int{4, 5},
		Config: image.Config{Width: 2, Height: 2, ColorModel: pal},
	}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "frames")
	frames, err := buildGiphyAnimationFrames(dir, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0].Delay != 40*time.Millisecond || frames[1].Delay != 50*time.Millisecond {
		t.Fatalf("frames = %+v", frames)
	}
	f, err := os.Open(frames[1].Path)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	_, _, b, _ := img.At(0, 0).RGBA()
	if b>>8 != 255 {
		t.Fatalf("second frame pixel blue = %d", b>>8)
	}
	cached, ok := loadCachedGiphyFrames(dir)
	if !ok || len(cached) != 2 || cached[0].Delay != frames[0].Delay {
		t.Fatalf("cache ok=%v %+v", ok, cached)
	}
	if err := os.WriteFile(filepath.Join(dir, "delays.txt"), []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadCachedGiphyFrames(dir); ok {
		t.Fatal("corrupt cache was accepted")
	}
}

func TestGiphyPreviewStepsThroughFrames(t *testing.T) {
	app := &App{
		Keys:        DefaultKeyMap(),
		GiphyAPIKey: "secret",
		Features:    FeatureFlags{FilePreviewInTerminal: true},
	}
	m := NewModel(app, "client", "user")
	m.app.GiphyPopupMode = true
	m.app.GiphyInputMode = false
	one := "https://media.giphy.com/media/aaa/200.gif"
	two := "https://media.giphy.com/media/bbb/200.gif"
	m.app.GiphyResults = []GiphyGIF{{URL: one}, {URL: two}}
	m.app.GiphyPreviewURL = one
	m.app.GiphyPreviewPath = "still.gif"
	req := m.app.GiphyPreviewRequest

	m, cmd := m.updateInternal(MsgGiphyAnimation{
		Request: req - 1,
		URL:     one,
		Frames: []giphyAnimFrame{
			{Path: "old-a.png", Delay: 40 * time.Millisecond},
			{Path: "old-b.png", Delay: 40 * time.Millisecond},
		},
	})
	if len(m.app.GiphyPreviewFrames) != 0 || cmd != nil {
		t.Fatal("stale animation was applied")
	}

	m, cmd = m.updateInternal(MsgGiphyAnimation{
		Request: req,
		URL:     one,
		Frames:  []giphyAnimFrame{{Path: "only.png", Delay: 40 * time.Millisecond}},
	})
	if len(m.app.GiphyPreviewFrames) != 0 || cmd != nil || m.giphyPreviewImagePath() != "still.gif" {
		t.Fatal("single frame replaced the still")
	}

	m, cmd = m.updateInternal(MsgGiphyAnimation{
		Request: req,
		URL:     one,
		Frames: []giphyAnimFrame{
			{Path: "a.png", Delay: 50 * time.Millisecond},
			{Path: "b.png", Delay: 80 * time.Millisecond},
		},
	})
	if cmd == nil || m.app.GiphyPreviewFrame != 0 || m.giphyPreviewImagePath() != "a.png" {
		t.Fatalf("frame=%d path=%q cmd=%v", m.app.GiphyPreviewFrame, m.giphyPreviewImagePath(), cmd != nil)
	}
	m, cmd = m.updateInternal(MsgGiphyPreviewFrame{Request: req})
	if m.giphyPreviewImagePath() != "b.png" || cmd == nil {
		t.Fatalf("path=%q cmd=%v", m.giphyPreviewImagePath(), cmd != nil)
	}
	m, cmd = m.updateInternal(MsgGiphyPreviewFrame{Request: req})
	if m.app.GiphyPreviewFrame != 0 || m.giphyPreviewImagePath() != "a.png" || cmd == nil {
		t.Fatalf("wrap frame=%d path=%q", m.app.GiphyPreviewFrame, m.giphyPreviewImagePath())
	}
	m, _ = m.updateInternal(MsgGiphyPreviewFrame{Request: req - 1})
	if m.app.GiphyPreviewFrame != 0 {
		t.Fatal("stale tick advanced the frame")
	}

	m, _ = m.handleGiphyKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if len(m.app.GiphyPreviewFrames) != 0 || m.app.GiphyPreviewPath != "" || m.app.GiphyPreviewURL != two {
		t.Fatalf("after move url=%q path=%q frames=%d", m.app.GiphyPreviewURL, m.app.GiphyPreviewPath, len(m.app.GiphyPreviewFrames))
	}
}

func TestCachedKittySequenceKeepsFrames(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, c color.RGBA) string {
		path := filepath.Join(dir, name)
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, c)
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := write("a.png", color.RGBA{R: 255, A: 255})
	b := write("b.png", color.RGBA{B: 255, A: 255})
	m := NewModel(&App{}, "client", "user")
	first := m.cachedKittySequence(a, 1, 2, 10, 8)
	if first == "" {
		t.Fatal("first frame did not encode")
	}
	if err := os.WriteFile(a, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.cachedKittySequence(a, 1, 2, 10, 8); got != first {
		t.Fatal("cached frame was encoded again")
	}
	second := m.cachedKittySequence(b, 1, 2, 10, 8)
	if second == "" || second == first {
		t.Fatal("second frame was not encoded")
	}
	if got := m.cachedKittySequence(a, 1, 2, 10, 8); got != first {
		t.Fatal("first frame was dropped")
	}
	if got := m.cachedKittySequence(a, 4, 2, 10, 8); got != "" {
		t.Fatal("moved placement reused a corrupt file")
	}
}

func twoFrameGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	f0 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	f1 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			f0.SetColorIndex(x, y, 1)
			f1.SetColorIndex(x, y, 2)
		}
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image:  []*image.Paletted{f0, f1},
		Delay:  []int{4, 5},
		Config: image.Config{Width: 2, Height: 2, ColorModel: pal},
	}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestEnsureAttachmentGIF(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	gifPath := filepath.Join(t.TempDir(), "anim.gif")
	if err := os.WriteFile(gifPath, twoFrameGIF(t), 0o600); err != nil {
		t.Fatal(err)
	}
	frames, err := ensureAttachmentGIF(gifPath)
	if err != nil || len(frames) != 2 || frames[0].Delay != 40*time.Millisecond {
		t.Fatalf("frames=%d err=%v", len(frames), err)
	}
	again, err := ensureAttachmentGIF(gifPath)
	if err != nil || len(again) != 2 || again[0].Path != frames[0].Path {
		t.Fatalf("cache frames=%d err=%v", len(again), err)
	}

	pngPath := filepath.Join(t.TempDir(), "still.png")
	f, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	got, err := ensureAttachmentGIF(pngPath)
	if err != nil || got != nil {
		t.Fatalf("png frames=%v err=%v", got, err)
	}

	bigPath := filepath.Join(t.TempDir(), "big.gif")
	big, err := os.Create(bigPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := big.Write([]byte("GIF89a")); err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(attachmentGIFMaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	big.Close()
	got, err = ensureAttachmentGIF(bigPath)
	if err != nil || got != nil {
		t.Fatalf("oversized frames=%v err=%v", got, err)
	}
}

func TestMessagePreviewAnimatesGIF(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	gifType := "image/gif"
	url1 := "https://graph.example/a.gif"
	url2 := "https://graph.example/b.gif"
	name1 := "a.gif"
	name2 := "b.gif"
	app := &App{
		Keys:     DefaultKeyMap(),
		Features: FeatureFlags{FilePreviewInTerminal: true},
	}
	m := NewModel(app, "client", "user")
	m.app.MessagePopupMode = true
	m.app.AttachmentCursorMode = true
	m.app.Messages = []Message{{
		Attachments: []MessageAttachment{
			{ID: "1", Name: &name1, ContentType: &gifType, ContentURL: &url1},
			{ID: "2", Name: &name2, ContentType: &gifType, ContentURL: &url2},
		},
	}}
	cachePath, ok := m.selectedAttachmentCachePath()
	if !ok {
		t.Fatal("no cache path")
	}
	if err := os.WriteFile(cachePath, twoFrameGIF(t), 0o600); err != nil {
		t.Fatal(err)
	}

	m, _ = m.updateInternal(MsgPreviewDownloaded{DestPath: cachePath + ".other"})
	if m.app.AttachmentGIFPath != "" {
		t.Fatal("unrelated download started playback")
	}
	m, cmd := m.updateInternal(MsgPreviewDownloaded{DestPath: cachePath})
	if cmd == nil || m.app.AttachmentGIFPath != cachePath {
		t.Fatalf("path=%q cmd=%v", m.app.AttachmentGIFPath, cmd != nil)
	}
	loaded, ok := cmd().(MsgAttachmentGIF)
	if !ok || loaded.Request != m.app.AttachmentGIFRequest || len(loaded.Frames) != 2 {
		t.Fatalf("loaded=%+v ok=%v", loaded, ok)
	}
	m, _ = m.updateInternal(MsgAttachmentGIF{Request: loaded.Request - 1, Path: cachePath, Frames: loaded.Frames})
	if len(m.app.AttachmentGIFFrames) != 0 {
		t.Fatal("stale frames applied")
	}
	m, cmd = m.updateInternal(loaded)
	if cmd == nil || m.attachmentPreviewImagePath(cachePath) != loaded.Frames[0].Path {
		t.Fatalf("showing %q", m.attachmentPreviewImagePath(cachePath))
	}
	m, cmd = m.updateInternal(MsgAttachmentGIFFrame{Request: loaded.Request})
	if m.app.AttachmentGIFFrame != 1 || cmd == nil {
		t.Fatalf("frame=%d cmd=%v", m.app.AttachmentGIFFrame, cmd != nil)
	}
	m, _ = m.updateInternal(MsgAttachmentGIFFrame{Request: loaded.Request - 1})
	if m.app.AttachmentGIFFrame != 1 {
		t.Fatal("stale tick advanced the frame")
	}

	m, _ = m.handleMessagePopupKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if len(m.app.AttachmentGIFFrames) != 0 || m.app.AttachmentGIFPath != "" || m.app.AttachmentSelectedIndex != 1 {
		t.Fatalf("after move index=%d path=%q frames=%d", m.app.AttachmentSelectedIndex, m.app.AttachmentGIFPath, len(m.app.AttachmentGIFFrames))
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
	var sawKey, sawQuery, sawRating, sawLimit bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey = r.URL.Query().Get("api_key") == "secret"
		sawQuery = r.URL.Query().Get("q") == "fine"
		sawRating = r.URL.Query().Get("rating") == "pg-13"
		sawLimit = r.URL.Query().Get("limit") == strconv.Itoa(giphyResultLimit)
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
	if !sawKey || !sawQuery || !sawRating || !sawLimit {
		t.Fatalf("request key=%v query=%v rating=%v limit=%v", sawKey, sawQuery, sawRating, sawLimit)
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
