package protocol

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

func TestImageDimensions(t *testing.T) {
	tests := []struct {
		name  string
		data  []byte
		wantW int
		wantH int
	}{
		{
			name:  "valid PNG 200x100",
			data:  makePNG(200, 100),
			wantW: 200,
			wantH: 100,
		},
		{
			name:  "valid PNG 1x1",
			data:  makePNG(1, 1),
			wantW: 1,
			wantH: 1,
		},
		{
			name:  "valid JPEG 50x30",
			data:  makeJPEG(50, 30),
			wantW: 50,
			wantH: 30,
		},
		{
			name:  "not an image",
			data:  []byte("hello world"),
			wantW: 0,
			wantH: 0,
		},
		{
			name:  "empty",
			data:  nil,
			wantW: 0,
			wantH: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, h := imageDimensions(tt.data)
			if w != tt.wantW || h != tt.wantH {
				t.Errorf("imageDimensions() = (%d, %d), want (%d, %d)", w, h, tt.wantW, tt.wantH)
			}
		})
	}
}

func makePNG(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func makeJPEG(width, height int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 255})
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

func TestIsImageFile(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"photo.jpg", true},
		{"photo.JPG", true},
		{"photo.jpeg", true},
		{"photo.png", true},
		{"photo.webp", true},
		{"photo.PNG", true},
		{"file.md", false},
		{"file.pdf", false},
		{"file.gif", false},
		{"file.mp4", false},
		{"file.txt", false},
		{"noext", false},
		{"", false},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := IsImageFile(tt.path); got != tt.want {
				t.Errorf("IsImageFile(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestBuildMultipartBody(t *testing.T) {
	data := []byte("hello world")
	reader, contentType, err := buildMultipartBody("chunkContent", "test.png", data)
	if err != nil {
		t.Fatalf("buildMultipartBody() error: %v", err)
	}

	if contentType == "" {
		t.Fatal("content type is empty")
	}
	if !bytes.Contains([]byte(contentType), []byte("multipart/form-data")) {
		t.Errorf("content type %q does not contain multipart/form-data", contentType)
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read body error: %v", err)
	}

	if !bytes.Contains(body, data) {
		t.Error("body does not contain file data")
	}
	if !bytes.Contains(body, []byte("chunkContent")) {
		t.Error("body does not contain field name")
	}
	if !bytes.Contains(body, []byte("test.png")) {
		t.Error("body does not contain filename")
	}
}

// Zalo answering a send with a bare string means the message did not go
// (2026-11-25/26: four of nine burst messages never arrived).
func TestParseMsgIDBareStringIsRefusal(t *testing.T) {
	id, err := parseMsgID([]byte(`{"msgId":7712345}`), "send message")
	if err != nil || id != "7712345" {
		t.Fatalf("object: id=%q err=%v", id, err)
	}
	id, err = parseMsgID([]byte(`"{\"msgId\":\"7712346\"}"`), "send message")
	if err != nil || id != "7712346" {
		t.Fatalf("double-encoded object: id=%q err=%v", id, err)
	}
	_, err = parseMsgID([]byte(`"Tin nhắn gửi quá nhanh"`), "send message")
	var re *RefusedError
	if !errors.As(err, &re) || re.Reply != "Tin nhắn gửi quá nhanh" {
		t.Fatalf("bare string: err=%v, want RefusedError carrying Zalo's text", err)
	}
	if !IsNotDelivered(err) {
		t.Fatal("a refusal must count as not delivered, so it is resent")
	}
	if !strings.Contains(err.Error(), "Nothing was sent") {
		t.Errorf("error should tell the model plainly that nothing was sent: %v", err)
	}
	if _, err = parseMsgID([]byte(`[1,2]`), "send message"); err == nil || IsNotDelivered(err) {
		t.Fatalf("unknown shape: err=%v, want a plain parse error (may have been delivered)", err)
	}
}
