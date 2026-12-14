package images

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/db"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

type fakeUsenet struct {
	data  []byte
	calls int
}

func (f *fakeUsenet) Binary(context.Context, []string, int) ([]byte, error) {
	f.calls++
	return spotnet.Special(f.data), nil
}

func pngBytes(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestProcessAndCache(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "t.db"), "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	// Images need a spot row only for orphan cleanup; cache works on IDs.
	c := &cache.Cache{Dir: filepath.Join(dir, "cache"), DB: d, Limit: func() int64 { return 1 << 20 }}
	u := &fakeUsenet{data: pngBytes(800, 1200)}
	s := &Service{Cache: c, Usenet: u}
	ref := spotnet.ImageRef{Segments: []string{"img1@spot.net"}}
	b, err := s.Get(ctx, 1, ref, cache.KindThumb)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != ThumbWidth || img.Bounds().Dy() != 132 {
		t.Fatalf("thumb %v %v", img.Bounds(), err)
	}
	full, _ := s.Get(ctx, 1, ref, cache.KindFull)
	fi, _, _ := image.Decode(bytes.NewReader(full))
	if fi.Bounds().Dx() != FullWidth {
		t.Fatalf("full %v", fi.Bounds())
	}
	if _, err := s.Get(ctx, 1, ref, cache.KindThumb); err != nil || u.calls != 1 {
		t.Fatalf("not served from cache: %d", u.calls)
	}
	// Garbage is remembered as "no image".
	u.data = []byte("geen plaatje")
	if _, err := s.Get(ctx, 2, ref, cache.KindThumb); err != ErrNoImage {
		t.Fatalf("garbage: %v", err)
	}
	if _, err := s.Get(ctx, 2, ref, cache.KindThumb); err != ErrNoImage || u.calls != 2 {
		t.Fatalf("missing not remembered: %d", u.calls)
	}
	// Images on websites are not fetched unless allowed, and not marked
	// missing, so they appear once allowed.
	var hits int
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer web.Close()
	allowed := false
	s.External = func() bool { return allowed }
	if _, err := s.Get(ctx, 3, spotnet.ImageRef{URL: web.URL + "/x.jpg"}, cache.KindThumb); err != ErrNoImage || hits != 0 {
		t.Fatalf("external image fetched while off: %v, %d hits", err, hits)
	}
	if c.Missing(ctx, 3) {
		t.Fatal("external image marked missing while off")
	}
}

func TestPublicIP(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.1", "172.16.0.1", "::1", "169.254.1.1", "100.64.1.1", "0.0.0.0"} {
		if publicIP(net.ParseIP(ip)) {
			t.Errorf("%s treated as public", ip)
		}
	}
	if !publicIP(net.ParseIP("93.184.216.34")) {
		t.Error("public address blocked")
	}
	s := &Service{}
	if _, err := s.fetchURL(context.Background(), "http://127.0.0.1:1/x.jpg"); err == nil {
		t.Error("local URL fetched")
	}
	if _, err := s.fetchURL(context.Background(), "file:///etc/passwd"); err != errBlockedURL {
		t.Error("file URL allowed")
	}
}
