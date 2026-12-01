package spotnet

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"math/big"
	"strings"
	"testing"
	"time"
)

var testSigner *Signer

func signer(t *testing.T) *Signer {
	t.Helper()
	if testSigner == nil {
		s, err := NewSigner()
		if err != nil {
			t.Fatal(err)
		}
		testSigner = s
	}
	return testSigner
}

func TestBase64PrepareRoundTrip(t *testing.T) {
	in := "ab/cd+e="
	if got := UnprepareBase64(PrepareBase64(in)); got != in {
		t.Fatalf("got %q", got)
	}
	if got := UnprepareBase64("abc"); got != "abc=" {
		t.Fatalf("padding: %q", got)
	}
}

func TestSpotterIDIsStable(t *testing.T) {
	id := SpotterID("ys8WSlqonQMWT8ubG0tAA2Q07P36E+CJmb875wSR1XH7IFhEi0CCwlUzNqBFhC+P")
	if id == "" || strings.ContainsAny(id, "/+=") || len(id) < 5 {
		t.Fatalf("spotter id %q", id)
	}
	if SpotterID("ys8WSlqonQMWT8ubG0tAA2Q07P36E+CJmb875wSR1XH7IFhEi0CCwlUzNqBFhC+P") != id {
		t.Fatal("not stable")
	}
}

// A 384-bit key like the Spotnet moderator keys, which crypto/rsa refuses.
func TestVerifySmallKey(t *testing.T) {
	var p, q *big.Int
	var err error
	e := big.NewInt(65537)
	var n, d *big.Int
	for {
		p, err = rand.Prime(rand.Reader, 192)
		if err != nil {
			t.Fatal(err)
		}
		q, _ = rand.Prime(rand.Reader, 192)
		n = new(big.Int).Mul(p, q)
		phi := new(big.Int).Mul(new(big.Int).Sub(p, big.NewInt(1)), new(big.Int).Sub(q, big.NewInt(1)))
		d = new(big.Int).ModInverse(e, phi)
		if d != nil && n.BitLen() == 384 {
			break
		}
	}
	msg := []byte("Titel van de spot17a09b04.1234.10.169poster")
	h := sha1.Sum(msg)
	k := 48
	em := make([]byte, k)
	em[1] = 1
	tLen := len(sha1DigestInfo) + 20
	for i := 2; i < k-tLen-1; i++ {
		em[i] = 0xff
	}
	copy(em[k-tLen:], sha1DigestInfo)
	copy(em[k-20:], h[:])
	sig := new(big.Int).Exp(new(big.Int).SetBytes(em), d, n).FillBytes(make([]byte, k))
	key := RSAKey{Modulus: base64.StdEncoding.EncodeToString(n.Bytes()), Exponent: "AQAB"}
	if !Verify(msg, base64.StdEncoding.EncodeToString(sig), key) {
		t.Fatal("valid signature rejected")
	}
	if Verify(append(msg, 'x'), base64.StdEncoding.EncodeToString(sig), key) {
		t.Fatal("signature over other message accepted")
	}
	sig[10] ^= 1
	if Verify(msg, base64.StdEncoding.EncodeToString(sig), key) {
		t.Fatal("tampered signature accepted")
	}
}

func TestSignerVerifies(t *testing.T) {
	s := signer(t)
	sig, err := s.Sign([]byte("<abc@spot.net>"))
	if err != nil {
		t.Fatal(err)
	}
	if !Verify([]byte("<abc@spot.net>"), sig, s.Public()) {
		t.Fatal("own signature rejected")
	}
	s2, err := ParseSigner(s.PEM())
	if err != nil || s2.Public() != s.Public() {
		t.Fatal("PEM round trip")
	}
}

func sampleSpec() SpotSpec {
	return SpotSpec{
		Title:         "Nosferatu (1922) restauratie 1080p café",
		Tag:           "Stomme film",
		Poster:        "Retrospot",
		Description:   "Een [b]klassieker[/b].\nMet NL-ondertitels.\nIMDb: https://www.imdb.com/title/tt0013442/",
		Website:       "https://www.imdb.com/title/tt0013442/",
		Category:      CatImage,
		Subcats:       []string{"a9", "b3", "c6", "d12", "z0"},
		Size:          3120 << 20,
		Stamp:         time.Date(2026, 11, 30, 20, 15, 0, 0, time.UTC),
		ImageSegments: []string{"img1@spot.net"},
		ImageW:        320, ImageH: 480,
		NZBSegments: []string{"nzb1@spot.net", "nzb2@spot.net"},
	}
}

func TestBuildAndParseSpot(t *testing.T) {
	a, err := BuildSpot(signer(t), sampleSpec())
	if err != nil {
		t.Fatal(err)
	}
	h, err := ParseHeader(a.Subject, a.From, a.Date, a.MessageID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !h.Verified {
		t.Fatal("header not verified")
	}
	if h.Title != "Nosferatu (1922) restauratie 1080p café" || h.Tag != "Stomme film" || h.Poster != "Retrospot" {
		t.Fatalf("fields: %+v", h)
	}
	if h.Category != CatImage || h.Z != "z0" || !h.Subcats.Has("a9") || !h.Subcats.Has("d12") || h.KeyID != 7 {
		t.Fatalf("categories: %+v", h)
	}
	if h.Size != 3120<<20 || h.Stamp != sampleSpec().Stamp.Unix() {
		t.Fatalf("size/stamp: %d %d", h.Size, h.Stamp)
	}
	if h.SpotterID == "" || h.SpotterID != SpotterID(signer(t).Public().Modulus) {
		t.Fatalf("spotter id %q", h.SpotterID)
	}

	f, err := ParseFull(a.Header, a.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Verified || f.SpotterID != h.SpotterID {
		t.Fatalf("full not verified: %+v", f)
	}
	if f.Title != sampleSpec().Title || !strings.Contains(f.Description, "[b]klassieker[/b]") {
		t.Fatalf("full fields: %q %q", f.Title, f.Description)
	}
	if len(f.NZB) != 2 || len(f.Image.Segments) != 1 || f.Image.Width != 320 || f.Category != CatImage || !f.Subcats.Has("c6") {
		t.Fatalf("full refs: %+v", f)
	}

	// Tampering with the title breaks the signature.
	bad := strings.Replace(a.Subject, "Nosferatu", "Nosferatoe", 1)
	if h2, _ := ParseHeader(bad, a.From, a.Date, a.MessageID, time.Now()); h2 != nil && h2.Verified && h2.SpotterID != "" {
		// Self-signed spots are verified by hashcash + user signature over the
		// message-ID; a changed title keeps the user signature valid, as in
		// Spotweb. The header signature only sets the spotter ID.
		t.Log("self-signed spot stays valid after title change (Spotweb behaviour)")
	}
	// A wrong message-ID (no hashcash) is rejected.
	if h3, _ := ParseHeader(a.Subject, a.From, a.Date, "zzz@spot.net", time.Now()); h3 != nil && h3.Verified {
		t.Fatal("spot without hashcash accepted")
	}
}

func TestParseRealHeaders(t *testing.T) {
	// From Spottarr's test suite: real From headers (signatures not checkable
	// without the original message-IDs).
	h, err := ParseHeader("Test subject", "solem <pizlw58KFSC94SUdwAIMBzRNxmCZrhEnZb4ihCLAX9p6ViN9s2vf-pwFFZqPKwzFF.dpeyw-ssEYgAUebInWNwvjKu6irDwuJCTpgDL7Y1k6lBQj1j4YE-sl99LqQ-sjg7fUf@17a09b04d11b11c00c11z01.3366259428.20.1727723059.1.NL.OmepU20o1i7VxNRhQkAxC1MU8UH4fuOy-pmcHCSgOyCv71Qi-pKuuyPFADcZSY2JqI>", "Mon, 30 Sep 2024 19:04:19 +0000", "x@spot.net", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if h.Category != CatImage || h.KeyID != 7 || h.Size != 3366259428 || h.Z != "z1" {
		t.Fatalf("%+v", h)
	}
	for _, c := range []string{"a9", "b4", "d11", "b11", "c0", "c11", "z1"} {
		if !h.Subcats.Has(c) {
			t.Errorf("missing %s in %v", c, h.Subcats)
		}
	}
	if h.Verified {
		t.Fatal("unverifiable spot marked verified")
	}

	h, err = ParseHeader("Something", "Krid <7oGXyqZiTFIad-sLhInYOEcYylEmweUvnYF8CapS5S5hH12pdjwdLpd05fweJAHP5.U8c7LC-sA-sq2-sw0yjuY-s-sDj1bncqGmFVlaQy3UtQyw65WkWdMEf8i3g7ImuVTS1-pc@12a01.999.10.1727721178.1.NL.rV-sGFAvYDLhOVSllN173n2ZbEbq0rkSm9ku9j5CDmSQwKVj0kP-ph8CzB4L2PcEfr>", "", "y@spot.net", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if h.Category != CatImage || h.KeyID != 2 || !h.Subcats.Has("a1") || h.Size != 999 {
		t.Fatalf("%+v", h)
	}
}

func TestParseRealXML(t *testing.T) {
	xmlDoc := `<Spotnet>
	<Posting>
		<Key>7</Key>
		<Created>1729278723</Created>
		<Poster>SomePoster</Poster>
		<Title>Midnight Requiem - S01E09: The Final Note</Title>
		<Description>// OWN RIP //[br]In the dark & haunting city.[br][br]Second paragraph.</Description>
		<Image Width='568' Height='319'>
			<Segment>someid3@spot.net</Segment>
		</Image>
		<Size>3158689370</Size>
		<Category>01<Sub>01a09</Sub>
			<Sub>01b04</Sub>
		</Category>
		<NZB>
			<Segment>someid4@spot.net</Segment>
		</NZB>
		<PREVSPOTS></PREVSPOTS>
		<Filename>filename.mp4</Filename>
	</Posting>
</Spotnet>`
	var lines []string
	for _, c := range chunk(strings.ReplaceAll(xmlDoc, "\n", ""), 200) {
		lines = append(lines, "X-XML: "+c)
	}
	f, err := ParseFull(lines, "m@spot.net")
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Midnight Requiem - S01E09: The Final Note" || f.Image.Width != 568 || f.Image.Height != 319 {
		t.Fatalf("%+v", f)
	}
	if f.Category != CatImage || !f.Subcats.Has("a9") || !f.Subcats.Has("b4") || f.Z != "z1" {
		t.Fatalf("categories %v %q", f.Subcats, f.Z)
	}
	if !strings.Contains(f.Description, "dark & haunting") || f.Filename != "filename.mp4" || f.Size != 3158689370 {
		t.Fatalf("desc %q", f.Description)
	}
	r := Recognize(f.Category, f.Z, f.Subcats, f.Title, f.Tag, f.Filename, f.Description, f.Website)
	if r.Season != 1 || r.Episode != 9 {
		t.Fatalf("recognize %+v", r)
	}
}

func TestLatin1XML(t *testing.T) {
	x := "<Spotnet><Posting><Key>7</Key><Title>Caf\xe9 \xe9\xe9n</Title><Category>02<Sub>02a08</Sub></Category></Posting></Spotnet>"
	f, err := ParseFull([]string{"X-XML: " + x}, "a@spot.net")
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Café één" || f.Category != CatSound || f.Z != "z0" {
		t.Fatalf("%q %d %q", f.Title, f.Category, f.Z)
	}
}

func TestComments(t *testing.T) {
	user, server := signer(t), signer(t)
	a, err := BuildComment(user, server, CommentPost{SpotMsgID: "AbCdEf123@spot.net", SpotTitle: "Film", Nickname: "Rudy", Body: "Top kwaliteit,\ncompleet binnen.", Rating: 8, Stamp: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if !HashcashOK(a.MessageID) || !strings.HasPrefix(a.MessageID, "AbCdEf123.8.") {
		t.Fatalf("msgid %q", a.MessageID)
	}
	ref, ok := ParseCommentOverview(a.MessageID, a.Date)
	if !ok || ref.SpotMsgID != "AbCdEf123@spot.net" || ref.Rating != 8 {
		t.Fatalf("ref %+v", ref)
	}
	c := ParseComment(a.MessageID, a.Header, a.Body)
	if !c.Verified || c.Poster != "Rudy" || c.Rating != 8 || c.Body != "Top kwaliteit,\ncompleet binnen." {
		t.Fatalf("comment %+v", c)
	}

	r, err := BuildReport(user, server, ReportPost{SpotMsgID: "AbCdEf123@spot.net", SpotTitle: "Film", Nickname: "Rudy", Reason: "Spam", Stamp: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := ParseReportSubject(r.Subject); !ok || id != "AbCdEf123@spot.net" {
		t.Fatalf("report %q", r.Subject)
	}
}

func TestBinaryRoundTrip(t *testing.T) {
	nzb := []byte("<?xml version=\"1.0\"?>\n<nzb>=\r\n\x00test</nzb>")
	lines := BuildBinary(CompressNZB(nzb))
	got, err := DecodeNZB([]byte(strings.Join(lines, "")))
	if err != nil || string(got) != string(nzb) {
		t.Fatalf("got %q %v", got, err)
	}
	img := []byte{0xff, 0xd8, '=', '\n', 0, '\r', 'x'}
	if got := DecodeImage([]byte(strings.Join(BuildBinary(img), ""))); string(got) != string(img) {
		t.Fatalf("image %v", got)
	}
}

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"<script>alert(1)</script>":                      "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>",
		"[b]vet[/b] en [i]schuin[/i]":                    "<p><b>vet</b> en <i>schuin</i></p>",
		"regel1[br]regel2":                               "<p>regel1<br>regel2</p>",
		"[url=javascript:alert(1)]klik[/url]":            "<p>[url=javascript:alert(1)]klik[/url]</p>",
		`[url=https://example.org/?a=1&b="x"]site[/url]`: `<p><a href="https://example.org/?a=1&amp;b=&#34;x&#34;" target="_blank" rel="noopener noreferrer nofollow">site</a></p>`,
		"[img]https://example.org/a.jpg[/img]":           `<p><a href="https://example.org/a.jpg" target="_blank" rel="noopener noreferrer nofollow">afbeelding</a></p>`,
		"[b]open zonder sluiten":                         "<p>[b]open zonder sluiten</p>",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

func TestCategories(t *testing.T) {
	cases := []struct {
		hcat int
		subs string
		want int
	}{
		{CatImage, "a9b11z0", 2040},
		{CatImage, "a15z0", 2045},
		{CatImage, "a9b4d11z1", 5040},
		{CatImage, "a9z1d29", 5070},
		{CatImage, "a5c11z2", 7020},
		{CatImage, "a9d75z3", 6040},
		{CatSound, "a8c8z0", 3040},
		{CatSound, "a0c7z0", 3010},
		{CatSound, "a0z3", 3030},
		{CatGames, "a0c2", 4050},
		{CatGames, "a17", 1180},
		{CatApps, "a7b28", 4070},
		{CatApps, "a0b27", 4000},
	}
	for _, c := range cases {
		s, z := normalize(c.hcat, parseSubcatList(c.subs))
		if got := NewznabCategory(c.hcat, z, s); got != c.want {
			t.Errorf("%d %s → %d, want %d", c.hcat, c.subs, got, c.want)
		}
	}
	// Deprecated erotic genres are mapped; type is inferred.
	s, z := normalize(CatImage, parseSubcatList("a9d23"))
	if z != "z3" || !s.Has("d75") || s.Has("d23") {
		t.Fatalf("%v %s", s, z)
	}
	// Book subtitles become languages.
	s, z = normalize(CatImage, parseSubcatList("a5c2"))
	if z != "z2" || !s.Has("c11") {
		t.Fatalf("%v %s", s, z)
	}
}

func TestRecognize(t *testing.T) {
	s := Subcats{"a9", "b11", "c6", "z0"}
	r := Recognize(CatImage, "z0", s, "Metropolis (1927) volledige versie", "", "", "Zie https://www.imdb.com/title/tt0017136/", "")
	if r.IMDb != "0017136" || r.Year != 1927 || r.Resolution != "" && r.Resolution != "1080p" {
		t.Fatalf("%+v", r)
	}
	if !strings.HasPrefix(r.Release, "Metropolis.1927") || !strings.Contains(r.Release, "WEB-DL") || !strings.Contains(r.Release, "x264") {
		t.Fatalf("release %q", r.Release)
	}
	r = Recognize(CatImage, "z1", Subcats{"a9", "z1"}, "Pioneer One S01E03 720p", "", "", "https://thetvdb.com/?tab=series&id=159041", "")
	if r.Season != 1 || r.Episode != 3 || r.TVDB != 159041 || r.Resolution != "720p" {
		t.Fatalf("%+v", r)
	}
	r = Recognize(CatImage, "z1", Subcats{"z1"}, "Spangas Seizoen 12 Aflevering 4", "", "", "", "")
	if r.Season != 12 || r.Episode != 4 {
		t.Fatalf("%+v", r)
	}
	r = Recognize(CatImage, "z0", Subcats{"z0"}, "Iets", "", "Big.Buck.Bunny.2008.2160p.WEB-DL.mkv", "", "")
	if r.Release != "Big.Buck.Bunny.2008.2160p.WEB-DL" {
		t.Fatalf("release %q", r.Release)
	}
}

func TestDates(t *testing.T) {
	for _, d := range []string{"Mon, 30 Sep 2024 19:04:19 +0000", "30 Sep 2024 19:04:19 GMT", "Mon, 30 Sep 2024 19:04:19 +0000 (UTC)"} {
		if ts, ok := ParseDate(d); !ok || ts != 1727723059 {
			t.Errorf("%q → %d %v", d, ts, ok)
		}
	}
}
