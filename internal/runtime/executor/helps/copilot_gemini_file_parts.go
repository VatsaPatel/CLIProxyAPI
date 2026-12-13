package helps

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/MoeForge/moego/base64"
	"github.com/MoeForge/moego/ojson"
	"github.com/ledongthuc/pdf"
)

// GitHub Copilot's Gemini models accept only "text" and "image_url" content parts. Anything else,
// such as the OpenAI "file" part the Claude translator emits for a PDF the agent read, fails the
// whole request with 400 "type has to be either 'image_url' or 'text'". The part then stays in the
// conversation history, so every later turn of that session fails too (verified 2026-12-10; PDFs
// are refused as file parts, as image_url data URLs and as Claude document blocks).
//
// NormalizeCopilotGeminiFilePartsDoc replaces such parts with text: a PDF's text layer when it has
// one, otherwise a note telling the model how to look at the file another way (for example
// rendering the pages to images and reading those).

const (
	copilotGeminiMaxPDFTextBytes  = 200_000
	copilotGeminiFilePartCacheCap = 64
)

var copilotGeminiFilePartCache = struct {
	sync.Mutex
	order []string
	text  map[string]string
}{text: map[string]string{}}

// RelayCopilotGeminiToolImagesDoc moves images out of tool messages into a user message right
// after the run of tool messages. Copilot's Gemini cannot see an image inside a tool message (it
// reports a blank image) and seems to count it as text, so a few page images there push the
// request over the limit and fail with 400 "invalid request body". The same images in a user
// message are read correctly (verified 2026-12-13 with Pi reading four CV page images).
func RelayCopilotGeminiToolImagesDoc(doc *ojson.Doc) {
	messages := doc.Get("messages").Array()
	out := make([]string, 0, len(messages)+2)
	var pending []string
	changed := false
	flush := func() {
		if len(pending) == 0 {
			return
		}
		parts := append([]string{textPartJSON("Images returned by the preceding tool call(s), in order:")}, pending...)
		out = append(out, `{"role":"user","content":[`+strings.Join(parts, ",")+`]}`)
		pending = nil
	}
	for _, message := range messages {
		if message.Get("role").String() != "tool" {
			flush()
			out = append(out, message.Raw)
			continue
		}
		content := message.Get("content")
		if !content.IsArray() {
			out = append(out, message.Raw)
			continue
		}
		var kept []string
		moved := 0
		for _, part := range content.Array() {
			if part.Get("type").String() == "image_url" {
				pending = append(pending, part.Raw)
				moved++
				continue
			}
			kept = append(kept, part.Raw)
		}
		if moved == 0 {
			out = append(out, message.Raw)
			continue
		}
		changed = true
		kept = append(kept, textPartJSON(fmt.Sprintf("[%d image(s) from this tool result follow in the next user message.]", moved)))
		m := ojson.NewDocString(message.Raw)
		_ = m.SetRaw("content", "["+strings.Join(kept, ",")+"]")
		out = append(out, m.String())
	}
	flush()
	if changed {
		_ = doc.SetRaw("messages", "["+strings.Join(out, ",")+"]")
	}
}

// NormalizeCopilotGeminiFilePartsDoc rewrites every non-text, non-image_url content part in Chat
// messages into a text part, in place.
func NormalizeCopilotGeminiFilePartsDoc(doc *ojson.Doc) {
	for i, message := range doc.Get("messages").Array() {
		content := message.Get("content")
		if !content.IsArray() {
			continue
		}
		for j, part := range content.Array() {
			switch part.Get("type").String() {
			case "text", "image_url":
				continue
			}
			path := "messages." + strconv.Itoa(i) + ".content." + strconv.Itoa(j)
			_ = doc.SetRaw(path, textPartJSON(copilotGeminiTextForPart(part)))
		}
	}
}

func textPartJSON(text string) string {
	d := ojson.NewDocString(`{"type":"text","text":""}`)
	_ = d.Set("text", text)
	return d.String()
}

func copilotGeminiTextForPart(part ojson.Result) string {
	partType := part.Get("type").String()
	if partType != "file" {
		return fmt.Sprintf("[A %q attachment was removed here: this model route accepts only text and images.]", partType)
	}
	name := part.Get("file.filename").String()
	if name == "" {
		name = "attachment"
	}
	dataURL := part.Get("file.file_data").String()
	mediaType, payload, ok := splitDataURL(dataURL)
	if !ok {
		return fmt.Sprintf("[File %q was removed here: this model route accepts only text and images, and its contents were not inline.]", name)
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(dataURL)))
	copilotGeminiFilePartCache.Lock()
	cached, hit := copilotGeminiFilePartCache.text[key]
	copilotGeminiFilePartCache.Unlock()
	if hit {
		return cached
	}
	text := copilotGeminiFileText(name, mediaType, payload)
	copilotGeminiFilePartCache.Lock()
	if _, exists := copilotGeminiFilePartCache.text[key]; !exists {
		copilotGeminiFilePartCache.text[key] = text
		copilotGeminiFilePartCache.order = append(copilotGeminiFilePartCache.order, key)
		if len(copilotGeminiFilePartCache.order) > copilotGeminiFilePartCacheCap {
			delete(copilotGeminiFilePartCache.text, copilotGeminiFilePartCache.order[0])
			copilotGeminiFilePartCache.order = copilotGeminiFilePartCache.order[1:]
		}
	}
	copilotGeminiFilePartCache.Unlock()
	return text
}

func splitDataURL(s string) (mediaType, payload string, ok bool) {
	rest, found := strings.CutPrefix(s, "data:")
	if !found {
		return "", "", false
	}
	meta, payload, found := strings.Cut(rest, ",")
	if !found || !strings.HasSuffix(meta, ";base64") {
		return "", "", false
	}
	return strings.TrimSuffix(meta, ";base64"), payload, true
}

func copilotGeminiFileText(name, mediaType, payload string) string {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload))
	if err != nil {
		return fmt.Sprintf("[File %q (%s) was removed here: this model route accepts only text and images, and the file could not be decoded.]", name, mediaType)
	}
	if strings.HasPrefix(mediaType, "text/") || mediaType == "application/json" {
		return fmt.Sprintf("[Contents of %s (%s), passed as text because this model route accepts only text and images:]\n%s", name, mediaType, truncateText(string(data)))
	}
	if mediaType != "application/pdf" {
		return fmt.Sprintf("[File %q (%s, %d bytes) was removed here: this model route accepts only text and images. Convert it to text or images with a tool and read that instead.]", name, mediaType, len(data))
	}
	pages, text := pdfPlainText(data)
	if strings.TrimSpace(text) == "" {
		return fmt.Sprintf("[PDF %q (%d pages, %d bytes) was removed here: this model route accepts only text and images, and this PDF has no text layer (it is probably scanned). To read it, render its pages to images with a tool (for example `pdftoppm -r 110 -jpeg <file.pdf> <prefix>`, or PyMuPDF) and read the page images.]", name, pages, len(data))
	}
	return fmt.Sprintf("[Text layer of PDF %q (%d pages), extracted by the proxy because this model route accepts only text and images. Layout, images and scanned parts are not included; render the pages to images with a tool if you need them.]\n%s", name, pages, truncateText(text))
}

func pdfPlainText(data []byte) (pages int, text string) {
	defer func() {
		if recover() != nil {
			text = ""
		}
	}()
	reader, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return 0, ""
	}
	pages = reader.NumPage()
	plain, err := reader.GetPlainText()
	if err != nil {
		return pages, ""
	}
	raw, err := io.ReadAll(io.LimitReader(plain, copilotGeminiMaxPDFTextBytes+1))
	if err != nil {
		return pages, ""
	}
	return pages, string(raw)
}

func truncateText(s string) string {
	if len(s) <= copilotGeminiMaxPDFTextBytes {
		return s
	}
	return s[:copilotGeminiMaxPDFTextBytes] + "\n[... truncated by the proxy ...]"
}
