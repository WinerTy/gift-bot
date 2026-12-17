package miniapp

import (
	"bytes"
	"context"
	"fmt"
	"giftBot/internal/domain/wish"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type downloadTransport struct {
	body []byte
	url  string
}

func (d *downloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	d.url = r.URL.String()
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(d.body)), Header: make(http.Header)}, nil
}
func TestPhotoProxyHidesTelegramDownloadURL(t *testing.T) {
	s := setup(t)
	item, err := s.wishes.CreateWish(context.Background(), wish.CreateWishParams{CreatedBy: 1, Title: "Фото", Type: wish.Private, PhotoFileIDs: []string{"new-photo"}})
	if err != nil {
		t.Fatal(err)
	}
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	transport := &downloadTransport{body: imageData.Bytes()}
	s.downloads = &http.Client{Transport: transport}
	target := fmt.Sprintf("/api/wishes/%d/photos/0", item.ID)
	response := call(t, s, 42, "GET", target, "")
	requireStatus(t, response, 200)
	if response.Header().Get("Content-Type") != "image/png" || !bytes.Equal(response.Body.Bytes(), imageData.Bytes()) {
		t.Fatal("proxy did not return image bytes")
	}
	if response.Header().Get("Location") != "" || strings.Contains(response.Body.String(), testToken) {
		t.Fatal("download exposed token")
	}
	if !strings.Contains(transport.url, testToken) {
		t.Fatal("test did not cover token-bearing server URL")
	}
	transport.url = ""
	requireStatus(t, call(t, s, 43, "GET", target, ""), 403)
	if transport.url != "" {
		t.Fatal("private photo was fetched before authorization")
	}
	requireStatus(t, call(t, s, 42, "GET", fmt.Sprintf("/api/wishes/%d/photos/99", item.ID), ""), 404)
}
func TestServerStopsWithCanceledContext(t *testing.T) {
	s := setup(t)
	s.http.Addr = "127.0.0.1:0"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
func TestUnknownJSONFieldsAreNotAccepted(t *testing.T) {
	req := httptest.NewRequest("POST", "/api/wishes", strings.NewReader(`{"title":"X","created_by":99}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	if decode(w, req, new(wishInput)) {
		t.Fatal("accepted actor ID from client")
	}
	requireStatus(t, w, 400)
}
