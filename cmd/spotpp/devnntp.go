package main

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/rudyh0/spot-plus-plus/internal/nntp/nntptest"
	"github.com/rudyh0/spot-plus-plus/internal/spotnet"
)

// devNNTP runs an in-memory news server filled with signed test spots, so
// Spot++ can be tried and tested without a Usenet account. The spots are
// clearly marked as test data.
func devNNTP(args []string) error {
	fs := flag.NewFlagSet("devnntp", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:1119", "listen address")
	n := fs.Int("spots", 300, "number of test spots")
	user := fs.String("user", "", "username (empty = no authentication)")
	pass := fs.String("password", "", "password")
	if err := fs.Parse(args); err != nil {
		return err
	}
	srv := nntptest.New()
	srv.Username, srv.Password = *user, *pass
	signer, err := spotnet.NewSigner()
	if err != nil {
		return err
	}
	commenter, _ := spotnet.NewSigner()
	type kind struct {
		cat     int
		subcats []string
		title   string
	}
	kinds := []kind{
		{0, []string{"a9", "b4", "c1", "d4", "z0"}, "Testfilm"},
		{0, []string{"a15", "b11", "c6", "d17", "z0"}, "Testfilm UHD"},
		{0, []string{"a9", "b4", "c2", "d11", "z1"}, "Testserie S01E0"},
		{0, []string{"a5", "c11", "d48", "z2"}, "Testboek"},
		{1, []string{"a1", "b0", "c4", "d2", "z0"}, "Testalbum"},
		{1, []string{"a0", "b2", "d18", "z3"}, "Testluisterboek"},
		{2, []string{"a0", "b0", "c3"}, "Testspel"},
		{3, []string{"a0", "b0"}, "Testapplicatie"},
		{0, []string{"a9", "b4", "d75", "z3"}, "Test erotiek"},
	}
	now := time.Now()
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < *n; i++ {
		k := kinds[i%len(kinds)]
		stamp := now.Add(-time.Duration(*n-i) * 37 * time.Minute)
		title := k.title + strconv.Itoa(i%9+1) + " (testdata " + strconv.Itoa(i) + ")"
		nzb := []byte(`<?xml version="1.0" encoding="UTF-8"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file poster="test" date="` + strconv.FormatInt(stamp.Unix(), 10) + `" subject="&quot;testdata.` + strconv.Itoa(i) + `.part01.rar&quot; yEnc (1/2)"><groups><group>alt.binaries.test</group></groups><segments><segment bytes="716800" number="1">t` + strconv.Itoa(i) + `a@test</segment><segment bytes="716800" number="2">t` + strconv.Itoa(i) + `b@test</segment></segments></file></nzb>`)
		nzbID := "nzb" + strconv.Itoa(i) + "." + strconv.Itoa(r.IntN(1e9)) + "@spot.net"
		srv.Add("alt.binaries.ftd", nzbID, []string{"Subject: nzb", "From: test <test@spot.net>", "Date: " + stamp.UTC().Format(time.RFC1123Z), "Message-ID: <" + nzbID + ">"}, spotnet.BuildBinary(spotnet.CompressNZB(nzb)))
		spec := spotnet.SpotSpec{
			Title: title, Tag: "test", Poster: []string{"Testposter", "Spotter", "Retro"}[i%3],
			Description: "Dit is een testspot van de Spot++-ontwikkelserver.\n[b]Geen echte inhoud.[/b]",
			Category:    k.cat, Subcats: k.subcats, Size: int64(r.IntN(20000)+50) << 20, Stamp: stamp,
			NZBSegments: []string{nzbID},
		}
		// Two in three spots get a test card as image (portrait or
		// landscape), so thumbnails, hover zoom and the lightbox can be tried.
		if i%3 != 2 {
			w, h := 400, 600
			if i%3 == 1 {
				w, h = 640, 400
			}
			imgID := "img" + strconv.Itoa(i) + "." + strconv.Itoa(r.IntN(1e9)) + "@spot.net"
			srv.Add("alt.binaries.ftd", imgID, []string{"Subject: image", "From: test <test@spot.net>", "Date: " + stamp.UTC().Format(time.RFC1123Z), "Message-ID: <" + imgID + ">"}, spotnet.BuildBinary(testCard(w, h, i)))
			spec.ImageSegments, spec.ImageW, spec.ImageH = []string{imgID}, w, h
		}
		a, err := spotnet.BuildSpot(signer, spec)
		if err != nil {
			return err
		}
		srv.Add("free.pt", a.MessageID, a.Header, a.Body)
		if i%4 == 0 {
			c, err := spotnet.BuildComment(commenter, nil, spotnet.CommentPost{SpotMsgID: a.MessageID, SpotTitle: title, Nickname: "Tester", Body: "Testreactie bij spot " + strconv.Itoa(i), Rating: i % 11, Stamp: stamp.Add(time.Hour)})
			if err == nil {
				srv.Add("free.usenet", c.MessageID, c.Header, c.Body)
			}
		}
		if i%50 == 0 {
			fmt.Fprintf(os.Stderr, "\r%d/%d spots", i, *n)
		}
	}
	srv.Add("free.willey", "report0@test", []string{"Subject: hallo", "From: x <x@test>", "Date: " + now.UTC().Format(time.RFC1123Z), "Message-ID: <report0@test>"}, []string{"x"})
	a, err := srv.Start(*addr)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "\rtest news server with %d spots on %s (no TLS)\n", *n, a)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	srv.Close()
	return nil
}

// testCard draws a plain test image: a colour gradient with stripes, a
// different hue for every spot. It is clearly not a real cover.
func testCard(w, h, n int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	base := uint8(n * 47)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{base + uint8(x*120/w), uint8(60 + y*140/h), 255 - base, 255}
			if (x+y)/24%2 == 0 {
				c.R, c.G, c.B = c.R/2+40, c.G/2+40, c.B/2+40
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 80})
	return b.Bytes()
}
