package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbletea"
	"github.com/nfnt/resize"
)

// isImageAttachment checks if the attachment is an image based on ContentType or file extension.
func isImageAttachment(att MessageAttachment) bool {
	if att.ContentType != nil && strings.HasPrefix(strings.ToLower(*att.ContentType), "image/") {
		return true
	}
	if att.Name != nil {
		ext := strings.ToLower(filepath.Ext(*att.Name))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" {
			return true
		}
	}
	if att.ContentURL != nil {
		ext := strings.ToLower(filepath.Ext(*att.ContentURL))
		if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" {
			return true
		}
	}
	return false
}

// getAttachmentCachePath returns the local cached path for an attachment.
func getAttachmentCachePath(att MessageAttachment) (string, error) {
	cacheDir, err := GetCacheDir()
	if err != nil {
		return "", err
	}
	previewsDir := filepath.Join(cacheDir, "previews")
	if err := os.MkdirAll(previewsDir, 0o700); err != nil {
		return "", err
	}

	var urlStr string
	if att.ContentURL != nil {
		urlStr = *att.ContentURL
	} else if att.Content != nil {
		urlStr = *att.Content
	} else {
		urlStr = att.ID
	}

	hash := sha256.Sum256([]byte(urlStr))
	hashStr := hex.EncodeToString(hash[:])

	ext := ".png"
	if att.Name != nil {
		if e := filepath.Ext(*att.Name); e != "" {
			ext = e
		}
	}

	return filepath.Join(previewsDir, hashStr+ext), nil
}

// MsgPreviewDownloaded is sent when a background preview image download completes.
type MsgPreviewDownloaded struct {
	DestPath string
	Err      error
}

// attachmentGIFMaxBytes skips compositing a huge chat GIF and leaves the still frame.
const attachmentGIFMaxBytes = 8 << 20

// MsgAttachmentGIF carries composited frames for a message-preview GIF.
// An empty Frames slice leaves the still on screen.
type MsgAttachmentGIF struct {
	Request int
	Path    string
	Frames  []giphyAnimFrame
}

// MsgAttachmentGIFFrame advances the message-preview GIF by one frame.
type MsgAttachmentGIFFrame struct {
	Request int
}

func (a *App) resetAttachmentGIF() {
	if a == nil {
		return
	}
	a.AttachmentGIFPath = ""
	a.AttachmentGIFFrames = nil
	a.AttachmentGIFFrame = 0
	a.AttachmentGIFRequest++
}

func attachmentGIFDir(cachePath string) (string, error) {
	dir, err := GetCacheDir()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte("attach:" + cachePath))
	return filepath.Join(dir, "gif-previews", hex.EncodeToString(sum[:])), nil
}

// ensureAttachmentGIF composites a cached GIF. A PNG, a one-frame GIF, or a
// file over attachmentGIFMaxBytes returns no frames.
func ensureAttachmentGIF(cachePath string) ([]giphyAnimFrame, error) {
	st, err := os.Stat(cachePath)
	if err != nil || st.Size() == 0 || st.Size() > attachmentGIFMaxBytes {
		return nil, nil
	}
	data, err := os.ReadFile(cachePath)
	if err != nil || !isGIF(data) {
		return nil, nil
	}
	dir, err := attachmentGIFDir(cachePath)
	if err != nil {
		return nil, err
	}
	if frames, ok := loadCachedGiphyFrames(dir); ok {
		return frames, nil
	}
	return buildGiphyAnimationFrames(dir, data)
}

func prepareAttachmentGIFCmd(cachePath string, request int) tea.Cmd {
	return func() tea.Msg {
		frames, err := ensureAttachmentGIF(cachePath)
		if err != nil || len(frames) < 2 {
			return MsgAttachmentGIF{Request: request, Path: cachePath}
		}
		return MsgAttachmentGIF{Request: request, Path: cachePath, Frames: frames}
	}
}

func attachmentGIFFrameCmd(request int, delay time.Duration) tea.Cmd {
	if delay < time.Millisecond {
		delay = 100 * time.Millisecond
	}
	return tea.Tick(delay, func(time.Time) tea.Msg {
		return MsgAttachmentGIFFrame{Request: request}
	})
}

// attachmentPreviewImagePath is the file drawn for the open attachment: the
// current composited frame, or the downloaded file until those frames exist.
func (m Model) attachmentPreviewImagePath(still string) string {
	if m.app == nil || still == "" || m.app.AttachmentGIFPath != still {
		return still
	}
	frames := m.app.AttachmentGIFFrames
	if len(frames) == 0 {
		return still
	}
	i := m.app.AttachmentGIFFrame
	if i < 0 || i >= len(frames) {
		i = 0
	}
	if p := frames[i].Path; p != "" {
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p
		}
	}
	return still
}

// selectedAttachmentCachePath is the preview file for the highlighted image.
func (m Model) selectedAttachmentCachePath() (string, bool) {
	if m.app == nil || !m.app.AttachmentCursorMode {
		return "", false
	}
	if m.app.MessageSelectedIndex < 0 || m.app.MessageSelectedIndex >= len(m.app.Messages) {
		return "", false
	}
	vAtts := viewableAttachments(m.app.Messages[m.app.MessageSelectedIndex])
	if m.app.AttachmentSelectedIndex < 0 || m.app.AttachmentSelectedIndex >= len(vAtts) {
		return "", false
	}
	att := vAtts[m.app.AttachmentSelectedIndex]
	if !isImageAttachment(att) || att.ContentURL == nil || *att.ContentURL == "" {
		return "", false
	}
	path, err := getAttachmentCachePath(att)
	if err != nil {
		return "", false
	}
	return path, true
}

func (m Model) startAttachmentGIF(cachePath string) (Model, tea.Cmd) {
	if cachePath == "" || !m.app.MessagePopupMode || !m.app.AttachmentCursorMode {
		return m, nil
	}
	if cachePath == m.app.AttachmentGIFPath {
		return m, nil
	}
	m.app.AttachmentGIFPath = cachePath
	m.app.AttachmentGIFFrames = nil
	m.app.AttachmentGIFFrame = 0
	m.app.AttachmentGIFRequest++
	return m, prepareAttachmentGIFCmd(cachePath, m.app.AttachmentGIFRequest)
}

// downloadPreviewCmd downloads a file attachment to cache silently.
func downloadPreviewCmd(clientID, fileURL, destPath string) tea.Cmd {
	return func() tea.Msg {
		token, err := GetValidTokenSilent(clientID)
		if err != nil {
			return MsgPreviewDownloaded{Err: err}
		}
		err = DownloadFile(token, fileURL, destPath)
		return MsgPreviewDownloaded{DestPath: destPath, Err: err}
	}
}

// kittySeqCache remembers encoded placements for one preview box. A GIF loop
// then reuses each frame instead of resampling it on every tick.
type kittySeqCache struct {
	x, y, cols, rows int
	cellW, cellH     int
	seqs             map[string]string
}

// cachedKittySequence returns the Kitty placement for this image and box,
// resampling only the first time that file is shown at this size.
func (m Model) cachedKittySequence(path string, x, y, cols, rows int) string {
	if m.kittySeq == nil {
		return kittyImageSequence(path, x, y, cols, rows)
	}
	cellW, cellH := getCellSize()
	c := m.kittySeq
	moved := c.seqs == nil || c.x != x || c.y != y || c.cols != cols || c.rows != rows || c.cellW != cellW || c.cellH != cellH
	if moved {
		c.x, c.y, c.cols, c.rows = x, y, cols, rows
		c.cellW, c.cellH = cellW, cellH
		c.seqs = make(map[string]string)
	}
	if seq, ok := c.seqs[path]; ok {
		return seq
	}
	if len(c.seqs) >= giphyPreviewMaxFrames*2 {
		c.seqs = make(map[string]string)
	}
	seq := kittyImageSequence(path, x, y, cols, rows)
	c.seqs[path] = seq
	return seq
}

// previewPixelSize fits an image inside maxW×maxH, shrinking only.
// An image already smaller than the box keeps its pixel size.
func previewPixelSize(origW, origH, maxW, maxH int) (int, int) {
	if origW < 1 {
		origW = 1
	}
	if origH < 1 {
		origH = 1
	}
	if maxW < 1 {
		maxW = 1
	}
	if maxH < 1 {
		maxH = 1
	}
	scaleX := float64(maxW) / float64(origW)
	scaleY := float64(maxH) / float64(origH)
	scale := scaleX
	if scaleY < scale {
		scale = scaleY
	}
	if scale > 1 {
		scale = 1
	}
	newW := int(float64(origW) * scale)
	newH := int(float64(origH) * scale)
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	return newW, newH
}

// kittyImageSequence generates the escape sequence to draw a high-quality centered image using Kitty Graphics Protocol.
func kittyImageSequence(filePath string, x, y, cols, rows int) string {
	file, err := os.Open(filePath)
	if err != nil {
		return ""
	}
	img, _, err := image.Decode(file)
	file.Close()
	if err != nil {
		return ""
	}

	bounds := img.Bounds()
	origW := bounds.Dx()
	origH := bounds.Dy()

	// 1. Get exact cell size in pixels
	cellW, cellH := getCellSize()

	// 2. Compute maximum available pixel dimensions
	maxPixelW := cols * cellW
	maxPixelH := rows * cellH

	// 3. Shrink to the preview box. A smaller image keeps its pixel size.
	newPixelW, newPixelH := previewPixelSize(origW, origH, maxPixelW, maxPixelH)

	// 4. Calculate cell columns and rows occupied by the new pixel dimensions
	c := int(float64(newPixelW)/float64(cellW) + 0.5)
	r := int(float64(newPixelH)/float64(cellH) + 0.5)
	if c < 1 {
		c = 1
	}
	if r < 1 {
		r = 1
	}
	if c > cols {
		c = cols
	}
	if r > rows {
		r = rows
	}

	// 5. Center the image inside the border box
	padX := (cols - c) / 2
	padY := (rows - r) / 2
	targetX := x + padX
	targetY := y + padY

	// 6. Resample only when the image has to shrink. A smaller image stays as decoded.
	resizedImg := img
	if newPixelW != origW || newPixelH != origH {
		resizedImg = resize.Resize(uint(newPixelW), uint(newPixelH), img, resize.Lanczos3)
	}

	// 7. Encode as PNG
	var buf bytes.Buffer
	if err := png.Encode(&buf, resizedImg); err != nil {
		return ""
	}
	pngBytes := buf.Bytes()
	encoded := base64.StdEncoding.EncodeToString(pngBytes)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\x1b[s\x1b[%d;%dH", targetY+1, targetX+1))

	const chunkSize = 4096
	totalLen := len(encoded)

	for i := 0; i < totalLen; i += chunkSize {
		end := i + chunkSize
		mVal := 1
		if end >= totalLen {
			end = totalLen
			mVal = 0
		}

		chunk := encoded[i:end]
		if i == 0 {
			sb.WriteString(fmt.Sprintf("\x1b_Ga=T,f=100,m=%d,c=%d,r=%d;%s\x1b\\", mVal, c, r, chunk))
		} else {
			sb.WriteString(fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", mVal, chunk))
		}
	}

	sb.WriteString("\x1b[u")
	return sb.String()
}

// clearKittyImagesCmd returns a Bubble Tea command to clear all displayed Kitty images.
func clearKittyImagesCmd() tea.Cmd {
	return func() tea.Msg {
		os.Stdout.Write([]byte("\x1b_Ga=d,d=a\x1b\\"))
		return nil
	}
}

// previewImage is used by the CLI subcommand "preview-image"
func previewImage(path string) {
	seq := kittyImageSequence(path, 0, 0, 80, 24)
	if seq != "" {
		fmt.Printf("\x1b_Ga=d,d=a\x1b\\%s\n", seq)
	}
	fmt.Println("Image preview loaded (Kitty Graphics Protocol). Press Enter to exit...")
	_, _ = os.Stdin.Read(make([]byte, 1))
}
