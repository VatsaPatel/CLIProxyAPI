package helps

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/MoeForge/moego/ojson"
)

// noisePNG makes a PNG data URL of about side*side*4 characters; noise does not compress.
func noisePNG(t *testing.T, side int, seed int64) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	rand.New(rand.NewSource(seed)).Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func imageMessage(url string) map[string]any {
	return map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "text", "text": "screenshot"},
		map[string]any{"type": "image_url", "image_url": map[string]any{"url": url, "detail": "high"}},
	}}
}

func chatBody(t *testing.T, messages ...any) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{"model": "gemini-4-neon", "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// imageStates reports each image message as "full", "small" or "dropped".
func imageStates(t *testing.T, body []byte) []string {
	t.Helper()
	if !json.Valid(body) {
		t.Fatal("result is not valid JSON")
	}
	var states []string
	for _, message := range ojson.GetBytes(body, "messages").Array() {
		part := message.Get("content.1")
		switch url := part.Get("image_url.url").String(); {
		case part.Get("text").String() == copilotGeminiDroppedImageNote:
			states = append(states, "dropped")
		case strings.HasPrefix(url, "data:image/jpeg"):
			states = append(states, "small")
		case url != "":
			states = append(states, "full")
		}
	}
	return states
}

func TestFitCopilotGeminiBodyLeavesSmallBodiesAlone(t *testing.T) {
	body := chatBody(t, imageMessage(noisePNG(t, 900, 1)))
	body = append(body[:len(body)-1], bytes.Repeat([]byte(" "), copilotGeminiBodyHighBytes-len(body))...)
	body = append(body, '}')
	if len(body) != copilotGeminiBodyHighBytes {
		t.Fatalf("test body is %d bytes", len(body))
	}
	if got := FitCopilotGeminiBody(body); !bytes.Equal(got, body) {
		t.Fatal("a body at the threshold must stay byte-identical")
	}
}

func TestFitCopilotGeminiBodyShrinksOldestFirst(t *testing.T) {
	var messages []any
	for i := range 6 {
		messages = append(messages, imageMessage(noisePNG(t, 500, int64(i)))) // about 1 MB each
	}
	got := FitCopilotGeminiBody(chatBody(t, messages...))
	if len(got) > copilotGeminiBodyHighBytes {
		t.Fatalf("still %d bytes", len(got))
	}
	states := imageStates(t, got)
	if states[0] != "small" || states[5] != "full" || !strings.HasPrefix(strings.Join(states, ","), "small,") || strings.Contains(strings.Join(states, ","), "full,small") {
		t.Fatalf("states = %v", states)
	}
	if ojson.GetBytes(got, "messages.0.content.1.image_url.detail").String() != "high" {
		t.Fatal("other image_url fields must stay")
	}
}

// Appending messages must not change what was sent before, except at the few turns where a cut
// happens.
func TestFitCopilotGeminiBodyKeepsPrefixStable(t *testing.T) {
	var messages []any
	var previous []string
	cuts, dropped := 0, false
	const turns = 60
	for i := range turns {
		messages = append(messages, imageMessage(noisePNG(t, 400, int64(i))), // about 640 KB
			map[string]any{"role": "assistant", "content": fmt.Sprintf("step %d", i)})
		got := FitCopilotGeminiBody(chatBody(t, messages...))
		if len(got) > copilotGeminiBodyHighBytes {
			t.Fatalf("turn %d: %d bytes", i, len(got))
		}
		states := imageStates(t, got)
		if states[len(states)-1] != "full" {
			t.Fatalf("turn %d: newest image is %s", i, states[len(states)-1])
		}
		var sent []string
		for _, m := range ojson.GetBytes(got, "messages").Array() {
			sent = append(sent, m.Raw)
		}
		for j := range previous {
			if previous[j] != sent[j] {
				cuts++
				break
			}
		}
		previous = sent
		dropped = dropped || states[0] == "dropped"
	}
	if cuts == 0 || cuts > turns/2 {
		t.Fatalf("prefix changed on %d of %d turns", cuts, turns)
	}
	if !dropped {
		t.Fatal("the oldest images should have been dropped by now")
	}
	t.Logf("prefix changed on %d of %d turns", cuts, turns)
}

func TestFitCopilotGeminiBodyUndecodableImages(t *testing.T) {
	junk := "data:image/webp;base64," + strings.Repeat("AAAA", 500_000) // 2 MB
	remote := "https://example.com/a.png"
	got := FitCopilotGeminiBody(chatBody(t, imageMessage(remote), imageMessage(junk), imageMessage(junk), imageMessage(junk)))
	if len(got) > copilotGeminiBodyHighBytes {
		t.Fatalf("still %d bytes", len(got))
	}
	if states := strings.Join(imageStates(t, got), ","); states != "full,dropped,dropped,full" {
		t.Fatalf("states = %s", states)
	}
	if ojson.GetBytes(got, "messages.3.content.1.image_url.url").String() != junk {
		t.Fatal("an undecodable image that fits must stay unchanged")
	}
}

func TestFitCopilotGeminiBodyTextOverLimit(t *testing.T) {
	body := chatBody(t, imageMessage(noisePNG(t, 100, 1)), map[string]any{"role": "user", "content": strings.Repeat("x", copilotGeminiBodyHighBytes)})
	if got := FitCopilotGeminiBody(body); !bytes.Equal(got, body) {
		t.Fatal("images cannot fix this body, so it must stay unchanged")
	}
}

func TestFitCopilotGeminiBodySingleHugeImage(t *testing.T) {
	got := FitCopilotGeminiBody(chatBody(t, imageMessage(noisePNG(t, 1300, 1))))
	if states := imageStates(t, got); len(got) > copilotGeminiBodyHighBytes || states[0] != "small" {
		t.Fatalf("%d bytes, states = %v", len(got), states)
	}
}

func TestSmallCopilotGeminiImageKeepsContentAndExif(t *testing.T) {
	// Left half red, right half transparent (white once flattened).
	src := image.NewNRGBA(image.Rect(0, 0, 2000, 1000))
	noise := rand.New(rand.NewSource(1))
	for y := range 1000 {
		for x := range 1000 {
			src.SetNRGBA(x, y, color.NRGBA{uint8(235 + noise.Intn(20)), uint8(noise.Intn(20)), uint8(noise.Intn(20)), 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	decode := func(url string) image.Image {
		t.Helper()
		_, payload, _ := splitDataURL(url)
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			t.Fatal(err)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	img := decode(smallCopilotGeminiImageURL("data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())))
	b := img.Bounds()
	if area := b.Dx() * b.Dy(); area > copilotGeminiSmallImagePixels || area < copilotGeminiSmallImagePixels*9/10 {
		t.Fatalf("size = %v", b)
	}
	if r, g, _, _ := img.At(b.Dx()/4, b.Dy()/2).RGBA(); r>>8 < 220 || g>>8 > 40 {
		t.Fatalf("left half should be red, got r=%d g=%d", r>>8, g>>8)
	}
	if _, g, _, _ := img.At(b.Dx()*3/4, b.Dy()/2).RGBA(); g>>8 < 245 {
		t.Fatalf("right half should be white, got g=%d", g>>8)
	}

	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, src, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte{0xff, 0xe1, 0, 12}, []byte("Exif\x00\x00TEST")...)
	data := append(append(append([]byte{}, photo.Bytes()[:2]...), exif...), photo.Bytes()[2:]...)
	small := smallCopilotGeminiImageURL("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data))
	decode(small)
	_, payload, _ := splitDataURL(small)
	out, _ := base64.StdEncoding.DecodeString(payload)
	if !bytes.Equal(jpegExifSegment(out), exif) {
		t.Fatal("Exif segment lost")
	}
}
