// Package images fetches spot images (from Usenet segments or, for old
// spots, a URL), decodes JPEG/PNG/GIF/BMP, scales them down and caches the
// result. Browsers only ever load images from Spot++ itself.
package images

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // register decoders
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/cache"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
	"github.com/rudyh0/spot-plus-plus/internal/third_party/bmp"
)

func init() {
	image.RegisterFormat("bmp", "BM", bmp.Decode, bmp.DecodeConfig)
}

// Sizes.
const (
	ThumbWidth = 88
	FullWidth  = 640
	maxSource  = 8 << 20
	// maxPixels limits what a small file may unpack to: decoding costs
	// about 8 bytes per pixel, so 16 MP is ~140 MB at most. Spot images are
	// shown at most 640 pixels wide.
	maxPixels = 16_000_000
)

// decodeSlots limits how many images are decoded at the same time, so a
// page full of spots with huge images cannot exhaust the memory of the
// machine (a 51 KB PNG can unpack to hundreds of megabytes).
var decodeSlots = make(chan struct{}, 2)

// ErrNoImage means the spot has no usable image.
var ErrNoImage = errors.New("no image")

// Fetcher gets the raw image bytes of a spot.
type Fetcher interface {
	Binary(ctx context.Context, segments []string, maxBytes int) ([]byte, error)
}

// Service serves cached images.
type Service struct {
	Cache  *cache.Cache
	Usenet Fetcher
	HTTP   *http.Client // for URL images; nil = a safe default
	// External reports whether images on websites may be fetched. nil or
	// false: only images on Usenet. Fetching from a website shows that
	// website the server's IP address.
	External func() bool
	flights  sync.Map // spotID -> *flight (one fetch per spot at a time)
}

type flight struct {
	done chan struct{}
	err  error
}

// Get returns a JPEG for a spot in the given kind (thumb or full).
func (s *Service) Get(ctx context.Context, spotID int64, ref spotnet.ImageRef, kind string) ([]byte, error) {
	if b, err := s.Cache.Get(ctx, spotID, kind); err == nil {
		return b, nil
	}
	if ref.Empty() || s.Cache.Missing(ctx, spotID) {
		return nil, ErrNoImage
	}
	f := &flight{done: make(chan struct{})}
	if v, loaded := s.flights.LoadOrStore(spotID, f); loaded {
		other := v.(*flight)
		select {
		case <-other.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if other.err != nil {
			return nil, other.err
		}
		return s.Cache.Get(ctx, spotID, kind)
	}
	f.err = s.load(context.WithoutCancel(ctx), spotID, ref)
	close(f.done)
	s.flights.Delete(spotID)
	if f.err != nil {
		return nil, f.err
	}
	return s.Cache.Get(ctx, spotID, kind)
}

func (s *Service) load(ctx context.Context, spotID int64, ref spotnet.ImageRef) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var raw []byte
	var err error
	if len(ref.Segments) > 0 {
		raw, err = s.Usenet.Binary(ctx, ref.Segments, maxSource*2)
		if err == nil {
			raw = spotnet.DecodeImage(raw)
		}
	} else {
		if s.External == nil || !s.External() {
			// Not marked missing: the image appears once this is allowed.
			return ErrNoImage
		}
		raw, err = s.fetchURL(ctx, ref.URL)
	}
	if err != nil {
		if isPermanent(err) {
			s.Cache.MarkMissing(ctx, spotID)
			return ErrNoImage
		}
		return err
	}
	select {
	case decodeSlots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	thumb, full, err := Process(raw)
	<-decodeSlots
	if err != nil {
		s.Cache.MarkMissing(ctx, spotID)
		return ErrNoImage
	}
	if err := s.Cache.Put(ctx, spotID, cache.KindThumb, thumb); err != nil {
		return err
	}
	return s.Cache.Put(ctx, spotID, cache.KindFull, full)
}

func isPermanent(err error) bool {
	m := err.Error()
	return strings.Contains(m, "no such article") || strings.Contains(m, "430") || strings.Contains(m, "423") ||
		errors.Is(err, errBlockedURL) || strings.Contains(m, "status 404") || strings.Contains(m, "status 410")
}

var errBlockedURL = errors.New("image URL not allowed")

// fetchURL downloads an old-style image URL. Only http(s) to public
// addresses is allowed (no access to the local network).
func (s *Service) fetchURL(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errBlockedURL
	}
	client := s.HTTP
	if client == nil {
		client = safeClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errBlockedURL
	}
	req.Header.Set("User-Agent", "Spot++")
	resp, err := client.Do(req)
	if err != nil {
		var oe *net.OpError
		if errors.As(err, &oe) && strings.Contains(err.Error(), errBlockedURL.Error()) {
			return nil, errBlockedURL
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image URL: status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSource+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSource {
		return nil, errBlockedURL
	}
	return b, nil
}

func safeClient() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return errBlockedURL
		}
		ip := net.ParseIP(host)
		if ip == nil || !publicIP(ip) {
			return errBlockedURL
		}
		return nil
	}}
	tr := &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second, Proxy: nil}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errBlockedURL
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errBlockedURL
		}
		return nil
	}}
}

func publicIP(ip net.IP) bool {
	return !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() ||
		// carrier-grade NAT 100.64.0.0/10
		(ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64))
}

// Process decodes an image and returns a thumbnail and a larger version,
// both as JPEG.
func Process(raw []byte) (thumb, full []byte, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxPixels {
		return nil, nil, errors.New("image too large")
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	if thumb, err = encode(Scale(img, ThumbWidth)); err != nil {
		return nil, nil, err
	}
	if full, err = encode(Scale(img, FullWidth)); err != nil {
		return nil, nil, err
	}
	return thumb, full, nil
}

func encode(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 84})
	return b.Bytes(), err
}

// Scale shrinks img to at most width pixels wide with area averaging (no
// upscaling). Transparent areas become white.
func Scale(img image.Image, width int) image.Image {
	sb := img.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	// Flatten onto white in RGBA.
	src := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(src, src.Bounds(), &image.Uniform{color.White}, image.Point{}, draw.Src)
	draw.Draw(src, src.Bounds(), img, sb.Min, draw.Over)
	if sw <= width {
		return src
	}
	dw := width
	dh := sh * dw / sw
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	fx := float64(sw) / float64(dw)
	fy := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		y0 := float64(y) * fy
		y1 := y0 + fy
		for x := 0; x < dw; x++ {
			x0 := float64(x) * fx
			x1 := x0 + fx
			var r, g, b, wsum float64
			for sy := int(y0); sy < int(ceil(y1)) && sy < sh; sy++ {
				wy := overlap(float64(sy), y0, y1)
				for sx := int(x0); sx < int(ceil(x1)) && sx < sw; sx++ {
					w := wy * overlap(float64(sx), x0, x1)
					if w <= 0 {
						continue
					}
					i := src.PixOffset(sx, sy)
					r += float64(src.Pix[i]) * w
					g += float64(src.Pix[i+1]) * w
					b += float64(src.Pix[i+2]) * w
					wsum += w
				}
			}
			o := dst.PixOffset(x, y)
			if wsum > 0 {
				dst.Pix[o] = uint8(r/wsum + .5)
				dst.Pix[o+1] = uint8(g/wsum + .5)
				dst.Pix[o+2] = uint8(b/wsum + .5)
			}
			dst.Pix[o+3] = 255
		}
	}
	return dst
}

func ceil(f float64) float64 {
	i := float64(int(f))
	if f > i {
		return i + 1
	}
	return i
}

// overlap returns how much of pixel [p, p+1) lies within [a, b).
func overlap(p, a, b float64) float64 {
	lo, hi := p, p+1
	if a > lo {
		lo = a
	}
	if b < hi {
		hi = b
	}
	if hi <= lo {
		return 0
	}
	return hi - lo
}
