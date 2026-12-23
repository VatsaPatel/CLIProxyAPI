package helps

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/draw"
	_ "image/gif" // decoder for image.Decode
	"image/jpeg"
	_ "image/png" // decoder for image.Decode
	"math"
	"strconv"
	"sync"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/ojson"
)

// GitHub Copilot's chat endpoint for Gemini answers a request body over 5 MiB with a plain-text
// "413 Request Entity Too Large". The limit counts every byte of the body, not only images
// (measured 2026-12-23: 5,242,880 bytes pass, 5,242,881 fail). A conversation full of screenshots
// reaches it long before the context window is full.
//
// FitCopilotGeminiBody leaves a body up to the high mark alone. Over it, it re-encodes images as
// smaller JPEGs, oldest first, and if that is not enough replaces the oldest ones with a note.
//
// The upstream caches by prefix, so old messages must not change on every turn. The function
// keeps no state for that. It replays the conversation message by message, and each time the
// running size passes the high mark it cuts down to a clearly lower mark. A later turn that only
// appends messages replays the same cuts, so the prefix stays the same until the next cut.

const (
	copilotGeminiBodyHighBytes = 5<<20 - 64<<10
	copilotGeminiBodyLowBytes  = 3584 << 10

	copilotGeminiSmallImagePixels  = 800_000
	copilotGeminiSmallImageQuality = 60
	copilotGeminiMaxDecodePixels   = 50_000_000
	copilotGeminiImageCacheBytes   = 64 << 20

	copilotGeminiDroppedImageNote = "[An earlier image was dropped here to fit this model route's request size limit. If you need it, read or capture it again.]"
)

type copilotGeminiBodyImage struct {
	path    string
	raw     string // the content part as the client sent it
	current string // the content part to send
	dropped bool
}

// FitCopilotGeminiBody returns body unchanged unless it is a Chat request over the high mark whose
// inline images can be reduced.
func FitCopilotGeminiBody(body []byte) []byte {
	if len(body) <= copilotGeminiBodyHighBytes {
		return body
	}
	doc := ojson.NewDoc(body)
	messages := doc.Get("messages").Array()

	// size and text are running totals over the replayed messages; text leaves the images out.
	// Each message counts one byte for its comma, so size starts at the same value every turn.
	size := len(body)
	perMessage := make([][]*copilotGeminiBodyImage, len(messages))
	imageBytes := 0
	for i, message := range messages {
		size -= len(message.Raw) + 1
		content := message.Get("content")
		if !content.IsArray() {
			continue
		}
		for j, part := range content.Array() {
			if part.Get("type").String() != "image_url" {
				continue
			}
			if _, _, ok := splitDataURL(part.Get("image_url.url").String()); !ok {
				continue
			}
			perMessage[i] = append(perMessage[i], &copilotGeminiBodyImage{
				path:    "messages." + strconv.Itoa(i) + ".content." + strconv.Itoa(j),
				raw:     part.Raw,
				current: part.Raw,
			})
			imageBytes += len(part.Raw)
		}
	}
	if imageBytes == 0 || len(body)-imageBytes > copilotGeminiBodyHighBytes {
		return body // images cannot bring this body under the limit
	}

	text := size
	var images []*copilotGeminiBodyImage
	for i, message := range messages {
		size += len(message.Raw) + 1
		text += len(message.Raw) + 1
		for _, img := range perMessage[i] {
			text -= len(img.raw)
			images = append(images, img)
		}
		if size > copilotGeminiBodyHighBytes {
			size = cutCopilotGeminiImages(images, size, text)
		}
	}

	changed := false
	for _, img := range images {
		if img.current != img.raw {
			changed = true
			_ = doc.SetRaw(img.path, img.current)
		}
	}
	if !changed {
		return body
	}
	return doc.Bytes()
}

// cutCopilotGeminiImages reduces images, given oldest first, and returns the new running size.
func cutCopilotGeminiImages(images []*copilotGeminiBodyImage, size, text int) int {
	if len(images) == 0 {
		return size
	}
	// With a lot of text the low mark may be out of reach. Always leave half of the room for
	// images in use, so that a cut does not throw away every image.
	low := max(copilotGeminiBodyLowBytes, (text+copilotGeminiBodyHighBytes)/2)
	replace := func(img *copilotGeminiBodyImage, part string) {
		size += len(part) - len(img.current)
		img.current = part
	}
	shrink := func(img *copilotGeminiBodyImage) {
		if !img.dropped && img.current == img.raw {
			replace(img, smallCopilotGeminiImagePart(img.raw))
		}
	}
	drop := func(img *copilotGeminiBodyImage) {
		if note := textPartJSON(copilotGeminiDroppedImageNote); !img.dropped && len(note) < len(img.current) {
			replace(img, note)
			img.dropped = true
		}
	}

	older, newest := images[:len(images)-1], images[len(images)-1]
	for _, step := range []func(*copilotGeminiBodyImage){shrink, drop} {
		for _, img := range older {
			if size <= low {
				return size
			}
			step(img)
		}
	}
	// The newest image is touched only when the request would fail otherwise.
	for _, step := range []func(*copilotGeminiBodyImage){shrink, drop} {
		if size > copilotGeminiBodyHighBytes {
			step(newest)
		}
	}
	return size
}

var copilotGeminiSmallImageCache = struct {
	sync.Mutex
	order [][sha256.Size]byte
	urls  map[[sha256.Size]byte]string
	bytes int
}{urls: map[[sha256.Size]byte]string{}}

// smallCopilotGeminiImagePart returns the image_url part with a smaller JPEG in it, or the same
// part when the image cannot be decoded or would not get smaller.
func smallCopilotGeminiImagePart(raw string) string {
	url := ojson.Get(raw, "image_url.url").String()
	key := sha256.Sum256([]byte(url))
	cache := &copilotGeminiSmallImageCache
	cache.Lock()
	small, hit := cache.urls[key]
	cache.Unlock()
	if !hit {
		small = smallCopilotGeminiImageURL(url)
		cache.Lock()
		if _, exists := cache.urls[key]; !exists {
			cache.urls[key] = small
			cache.order = append(cache.order, key)
			cache.bytes += len(small)
			for cache.bytes > copilotGeminiImageCacheBytes || len(cache.order) > 4096 {
				cache.bytes -= len(cache.urls[cache.order[0]])
				delete(cache.urls, cache.order[0])
				cache.order = cache.order[1:]
			}
		}
		cache.Unlock()
	}
	if small == "" {
		return raw
	}
	doc := ojson.NewDocString(raw)
	if err := doc.SetRaw("image_url.url", `"`+small+`"`); err != nil {
		return raw
	}
	return doc.String()
}

// smallCopilotGeminiImageURL returns "" when the image should stay as it is.
func smallCopilotGeminiImageURL(url string) (small string) {
	defer func() {
		if recover() != nil {
			small = ""
		}
	}()
	_, payload, ok := splitDataURL(url)
	if !ok {
		return ""
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return ""
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > copilotGeminiMaxDecodePixels/cfg.Height {
		return ""
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return ""
	}
	// JPEG has no transparency, so flatten onto white.
	flat := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), src, src.Bounds().Min, draw.Over)

	var out bytes.Buffer
	if err = jpeg.Encode(&out, downscaleRGBA(flat, copilotGeminiSmallImagePixels), &jpeg.Options{Quality: copilotGeminiSmallImageQuality}); err != nil {
		return ""
	}
	encoded := out.Bytes()
	if exif := jpegExifSegment(data); exif != nil { // keeps the orientation of a photo
		encoded = append(append(append([]byte{}, encoded[:2]...), exif...), encoded[2:]...)
	}
	small = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(encoded)
	if len(small) >= len(url) {
		return ""
	}
	return small
}

// downscaleRGBA shrinks an opaque image to at most maxPixels, averaging the source area under
// each target pixel. The limit is on area, not on the longer side, so that a tall page
// screenshot stays readable.
func downscaleRGBA(src *image.RGBA, maxPixels int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w*h <= maxPixels {
		return src
	}
	scale := math.Sqrt(float64(maxPixels) / float64(w*h))
	dw, dh := max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	columns, rows := areaSpans(w, dw), areaSpans(h, dh)

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	sums := make([]float32, dw*3)
	for y, row := range rows {
		clear(sums)
		for i, wy := range row.weights {
			line := src.Pix[(row.start+i)*src.Stride:]
			for x, column := range columns {
				var r, g, b float32
				for k, wx := range column.weights {
					p := line[(column.start+k)*4:]
					r += wx * float32(p[0])
					g += wx * float32(p[1])
					b += wx * float32(p[2])
				}
				sums[x*3] += wy * r
				sums[x*3+1] += wy * g
				sums[x*3+2] += wy * b
			}
		}
		out := dst.Pix[y*dst.Stride:]
		for x := range dw {
			for c := range 3 {
				out[x*4+c] = uint8(min(255, sums[x*3+c]+0.5))
			}
			out[x*4+3] = 255
		}
	}
	return dst
}

type areaSpan struct {
	start   int
	weights []float32
}

// areaSpans gives, for each of dst cells, the source cells it covers and their share of it.
func areaSpans(src, dst int) []areaSpan {
	spans := make([]areaSpan, dst)
	step := float64(src) / float64(dst)
	for i := range spans {
		from, to := float64(i)*step, math.Min(float64(i+1)*step, float64(src))
		first := int(from)
		last := min(int(math.Ceil(to)), src)
		weights := make([]float32, 0, last-first)
		for s := first; s < last; s++ {
			covered := math.Min(to, float64(s+1)) - math.Max(from, float64(s))
			weights = append(weights, float32(covered/(to-from)))
		}
		spans[i] = areaSpan{first, weights}
	}
	return spans
}

// jpegExifSegment returns the whole Exif APP1 segment of a JPEG file, or nil.
func jpegExifSegment(data []byte) []byte {
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8}) {
		return nil
	}
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xff && data[pos+1] != 0xda; {
		end := pos + 2 + int(data[pos+2])<<8 + int(data[pos+3])
		if end > len(data) {
			return nil
		}
		if data[pos+1] == 0xe1 && bytes.HasPrefix(data[pos+4:end], []byte("Exif\x00\x00")) {
			return data[pos:end]
		}
		pos = end
	}
	return nil
}
