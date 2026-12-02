package spotnet

import (
	"sort"
	"strconv"
	"strings"
)

// Head categories.
const (
	CatImage = 0
	CatSound = 1
	CatGames = 2
	CatApps  = 3
)

// Option is one subcategory value, such as a9 (x264) in the image category.
type Option struct {
	Code  string   `json:"code"` // e.g. "a9"
	EN    string   `json:"en"`
	NL    string   `json:"nl"`
	Types []string `json:"types"` // z-codes it can be chosen for; empty = deprecated
}

// Field groups options with the same letter (a, b, c, d, z).
type Field struct {
	Letter  string   `json:"letter"`
	EN      string   `json:"en"`
	NL      string   `json:"nl"`
	Options []Option `json:"options"`
}

// HeadCategory is one of the four Spotnet head categories.
type HeadCategory struct {
	ID     int      `json:"id"`
	EN     string   `json:"en"`
	NL     string   `json:"nl"`
	Types  []Option `json:"types"` // z options (movie, series, ...); for games/apps a single "all"
	Fields []Field  `json:"fields"`
}

func o(code, en, nl string, types ...string) Option {
	return Option{Code: code, EN: en, NL: nl, Types: types}
}

var (
	img4  = []string{"z0", "z1", "z3"}
	img4b = []string{"z0", "z1", "z2", "z3"}
	snd   = []string{"z0", "z1", "z2", "z3"}
)

// Catalog lists all categories, following Spotweb's SpotCategories.
var Catalog = []HeadCategory{
	{ID: CatImage, EN: "Image", NL: "Beeld",
		Types: []Option{o("z0", "Movie", "Film"), o("z1", "Series", "Serie"), o("z2", "Book", "Boek"), o("z3", "Erotica", "Erotiek"), o("z4", "Picture", "Afbeelding")},
		Fields: []Field{
			{Letter: "a", EN: "Format", NL: "Formaat", Options: []Option{
				o("a0", "DivX", "DivX", img4...), o("a1", "WMV", "WMV", img4...), o("a2", "MPG", "MPG", img4...),
				o("a3", "DVD5", "DVD5", img4...), o("a4", "HD other", "HD overig"), o("a5", "ePub", "ePub", "z2"),
				o("a6", "Blu-ray", "Blu-ray", img4...), o("a7", "HD-DVD", "HD-DVD"), o("a8", "WMV HD", "WMV HD"),
				o("a9", "x264", "x264", img4...), o("a10", "DVD9", "DVD9", img4...), o("a11", "PDF", "PDF", "z2"),
				o("a12", "Bitmap", "Bitmap", "z4"), o("a13", "Vector", "Vector", "z4"), o("a14", "3D", "3D", img4...),
				o("a15", "UHD", "UHD", img4...),
			}},
			{Letter: "b", EN: "Source", NL: "Bron", Options: []Option{
				o("b0", "CAM", "CAM", img4...), o("b1", "(S)VCD", "(S)VCD"), o("b2", "Promo", "Promo"),
				o("b3", "Retail", "Retail", img4b...), o("b4", "TV", "TV", img4...), o("b6", "Satellite", "Satelliet"),
				o("b7", "R5", "R5", img4...), o("b8", "Telecine", "Telecine"), o("b9", "Telesync", "Telesync", img4...),
				o("b10", "Scan", "Scan", "z2"), o("b11", "WEB-DL", "WEB-DL", img4...), o("b12", "WEBRip", "WEBRip", img4...),
				o("b13", "HDRip", "HDRip", img4...),
			}},
			{Letter: "c", EN: "Language", NL: "Taal", Options: []Option{
				o("c0", "No subtitles", "Geen ondertitels", img4...),
				o("c1", "Dutch subtitles (external)", "NL ondertitels (extern)", img4...),
				o("c2", "Dutch subtitles (built-in)", "NL ondertitels (ingebrand)", img4...),
				o("c3", "English subtitles (external)", "EN ondertitels (extern)", img4...),
				o("c4", "English subtitles (built-in)", "EN ondertitels (ingebrand)", img4...),
				o("c6", "Dutch subtitles (selectable)", "NL ondertitels (selecteerbaar)", img4...),
				o("c7", "English subtitles (selectable)", "EN ondertitels (selecteerbaar)", img4...),
				o("c10", "English audio/written", "Engels gesproken/geschreven", img4b...),
				o("c11", "Dutch audio/written", "Nederlands gesproken/geschreven", img4b...),
				o("c12", "German audio/written", "Duits gesproken/geschreven", img4b...),
				o("c13", "French audio/written", "Frans gesproken/geschreven", img4b...),
				o("c14", "Spanish audio/written", "Spaans gesproken/geschreven", img4b...),
				o("c15", "Asian audio/written", "Aziatisch gesproken/geschreven", img4b...),
			}},
			{Letter: "d", EN: "Genre", NL: "Genre", Options: []Option{
				o("d0", "Action", "Actie", "z0", "z1"), o("d1", "Adventure", "Avontuur", "z0", "z1", "z2"),
				o("d2", "Animation", "Animatie", "z0", "z1"), o("d3", "Cabaret", "Cabaret", "z0", "z1"),
				o("d4", "Comedy", "Komedie", "z0", "z1"), o("d5", "Crime", "Misdaad", "z0", "z1", "z2"),
				o("d6", "Documentary", "Documentaire", "z0", "z1"), o("d7", "Drama", "Drama", "z0", "z1", "z2"),
				o("d8", "Family", "Familie", "z0", "z1"), o("d9", "Fantasy", "Fantasy", "z0", "z1", "z2"),
				o("d10", "Arthouse", "Arthouse", "z0", "z1"), o("d11", "Television", "Televisie", "z0", "z1"),
				o("d12", "Horror", "Horror", "z0", "z1"), o("d13", "Music", "Muziek", "z0", "z1"),
				o("d14", "Musical", "Musical", "z0", "z1"), o("d15", "Mystery", "Mysterie", "z0", "z1", "z2"),
				o("d16", "Romance", "Romantiek", "z0", "z1", "z2"), o("d17", "Science fiction", "Sciencefiction", "z0", "z1", "z2"),
				o("d18", "Sport", "Sport", "z0", "z1"), o("d19", "Short film", "Korte film", "z0", "z1"),
				o("d20", "Thriller", "Thriller", "z0", "z1", "z2"), o("d21", "War", "Oorlog", "z0", "z1", "z2"),
				o("d22", "Western", "Western", "z0", "z1"),
				o("d28", "Asian", "Aziatisch", "z0", "z1"), o("d29", "Anime", "Anime", "z0", "z1"),
				o("d30", "Cover", "Cover", "z2"), o("d31", "Comic book", "Stripboek", "z2"), o("d32", "Cartoons", "Cartoons", "z2"),
				o("d33", "Youth", "Jeugd", "z2"), o("d34", "Business", "Zakelijk", "z2"), o("d35", "Computer", "Computer", "z2"),
				o("d36", "Hobby", "Hobby", "z2"), o("d37", "Cooking", "Koken", "z2"), o("d38", "Handwork", "Knutselen", "z2"),
				o("d39", "Craftwork", "Handwerk", "z2"), o("d40", "Health", "Gezondheid", "z2"),
				o("d41", "History", "Geschiedenis", "z0", "z1", "z2"), o("d42", "Psychology", "Psychologie", "z2"),
				o("d43", "Newspaper", "Krant", "z2"), o("d44", "Magazine", "Tijdschrift", "z2"), o("d45", "Science", "Wetenschap", "z2"),
				o("d46", "Women", "Vrouw", "z2"), o("d47", "Religion", "Religie", "z2"), o("d48", "Novel", "Roman", "z2"),
				o("d49", "Biography", "Biografie", "z2"), o("d50", "Detective", "Detective", "z0", "z1", "z2"),
				o("d51", "Animals", "Dieren", "z0", "z1", "z2"), o("d52", "Humor", "Humor", "z0", "z1", "z2"),
				o("d53", "Travel", "Reizen", "z2"), o("d54", "True story", "Waargebeurd", "z0", "z1"),
				o("d55", "Non-fiction", "Non-fictie", "z2"), o("d56", "Politics", "Politiek"), o("d57", "Poetry", "Poëzie", "z2"),
				o("d58", "Fairy tale", "Sprookje", "z2"), o("d59", "Technical", "Techniek", "z2"), o("d60", "Art", "Kunst", "z2"),
				o("d72", "Bi", "Bi", "z3"), o("d73", "Lesbian", "Lesbisch", "z3"), o("d74", "Gay", "Homo", "z3"),
				o("d75", "Hetero", "Hetero", "z3"), o("d76", "Amateur", "Amateur", "z3"), o("d77", "Group", "Groep", "z3"),
				o("d78", "POV", "POV", "z3"), o("d79", "Solo", "Solo", "z3"), o("d80", "Young", "Jong", "z3"),
				o("d81", "Soft", "Soft", "z3"), o("d82", "Fetish", "Fetisj", "z3"), o("d83", "Old", "Oud", "z3"),
				o("d84", "Fat", "Dik", "z3"), o("d85", "SM", "SM", "z3"), o("d86", "Rough", "Ruig", "z3"),
				o("d87", "Dark", "Donker", "z3"), o("d88", "Hentai", "Hentai", "z3"), o("d89", "Outdoors", "Buiten", "z3"),
			}},
		}},
	{ID: CatSound, EN: "Sound", NL: "Geluid",
		Types: []Option{o("z0", "Album", "Album"), o("z1", "Liveset", "Liveset"), o("z2", "Podcast", "Podcast"), o("z3", "Audiobook", "Luisterboek")},
		Fields: []Field{
			{Letter: "a", EN: "Format", NL: "Formaat", Options: []Option{
				o("a0", "MP3", "MP3", snd...), o("a1", "WMA", "WMA", snd...), o("a2", "WAV", "WAV", snd...), o("a3", "OGG", "OGG", snd...),
				o("a4", "EAC", "EAC", snd...), o("a5", "DTS", "DTS", snd...), o("a6", "AAC", "AAC", snd...), o("a7", "APE", "APE", snd...),
				o("a8", "FLAC", "FLAC", snd...),
			}},
			{Letter: "b", EN: "Source", NL: "Bron", Options: []Option{
				o("b0", "CD", "CD", snd...), o("b1", "Radio", "Radio", snd...), o("b2", "Compilation", "Compilatie"),
				o("b3", "DVD", "DVD", snd...), o("b4", "Other", "Overig"), o("b5", "Vinyl", "Vinyl", snd...), o("b6", "Stream", "Stream", snd...),
			}},
			{Letter: "c", EN: "Bitrate", NL: "Bitrate", Options: []Option{
				o("c0", "Variable", "Variabel", snd...), o("c1", "< 96 kbit", "< 96 kbit", snd...), o("c2", "96 kbit", "96 kbit", snd...),
				o("c3", "128 kbit", "128 kbit", snd...), o("c4", "160 kbit", "160 kbit", snd...), o("c5", "192 kbit", "192 kbit", snd...),
				o("c6", "256 kbit", "256 kbit", snd...), o("c7", "320 kbit", "320 kbit", snd...), o("c8", "Lossless", "Lossless", snd...),
				o("c9", "Other", "Overig", snd...),
			}},
			{Letter: "d", EN: "Genre", NL: "Genre", Options: []Option{
				o("d0", "Blues", "Blues", snd...), o("d1", "Compilation", "Compilatie", snd...), o("d2", "Cabaret", "Cabaret", snd...),
				o("d3", "Dance", "Dance", snd...), o("d4", "Various", "Diversen", snd...), o("d5", "Hardcore", "Hardcore", snd...),
				o("d6", "World", "Wereld"), o("d7", "Jazz", "Jazz", snd...), o("d8", "Youth", "Jeugd", snd...),
				o("d9", "Classical", "Klassiek", snd...), o("d10", "Kleinkunst", "Kleinkunst"), o("d11", "Dutch", "Nederlandstalig", snd...),
				o("d12", "New Age", "New Age"), o("d13", "Pop", "Pop", snd...), o("d14", "RnB", "RnB", snd...),
				o("d15", "Hiphop", "Hiphop", snd...), o("d16", "Reggae", "Reggae", snd...), o("d17", "Religious", "Religieus"),
				o("d18", "Rock", "Rock", snd...), o("d19", "Soundtracks", "Soundtracks", snd...), o("d20", "Other", "Overig"),
				o("d21", "Hardstyle", "Hardstyle"), o("d22", "Asian", "Aziatisch"), o("d23", "Disco", "Disco", snd...),
				o("d24", "Classics", "Oldies", snd...), o("d25", "Metal", "Metal", snd...), o("d26", "Country", "Country", snd...),
				o("d27", "Dubstep", "Dubstep", snd...), o("d28", "Nederhop", "Nederhop", snd...), o("d29", "DnB", "DnB", snd...),
				o("d30", "Electro", "Electro", snd...), o("d31", "Folk", "Folk", snd...), o("d32", "Soul", "Soul", snd...),
				o("d33", "Trance", "Trance", snd...), o("d34", "Balkan", "Balkan", snd...), o("d35", "Techno", "Techno", snd...),
				o("d36", "Ambient", "Ambient", snd...), o("d37", "Latin", "Latin", snd...), o("d38", "Live", "Live", snd...),
			}},
		}},
	{ID: CatGames, EN: "Games", NL: "Spellen",
		Types: []Option{o("zz", "All", "Alles")},
		Fields: []Field{
			{Letter: "a", EN: "Platform", NL: "Platform", Options: []Option{
				o("a0", "Windows", "Windows", "zz"), o("a1", "Macintosh", "Macintosh", "zz"), o("a2", "Linux", "Linux", "zz"),
				o("a3", "PlayStation", "PlayStation", "zz"), o("a4", "PlayStation 2", "PlayStation 2", "zz"), o("a5", "PSP", "PSP", "zz"),
				o("a6", "Xbox", "Xbox", "zz"), o("a7", "Xbox 360", "Xbox 360", "zz"), o("a8", "Game Boy Advance", "Game Boy Advance", "zz"),
				o("a9", "GameCube", "GameCube", "zz"), o("a10", "Nintendo DS", "Nintendo DS", "zz"), o("a11", "Nintendo Wii", "Nintendo Wii", "zz"),
				o("a12", "PlayStation 3", "PlayStation 3", "zz"), o("a13", "Windows Phone", "Windows Phone", "zz"), o("a14", "iOS", "iOS", "zz"),
				o("a15", "Android", "Android", "zz"), o("a16", "Nintendo 3DS", "Nintendo 3DS", "zz"), o("a17", "PlayStation 4", "PlayStation 4", "zz"),
				o("a18", "Xbox One", "Xbox One", "zz"),
			}},
			{Letter: "b", EN: "Format", NL: "Formaat", Options: []Option{
				o("b0", "ISO", "ISO"), o("b1", "Rip", "Rip", "zz"), o("b2", "Retail", "Retail", "zz"), o("b3", "DLC", "DLC", "zz"),
				o("b5", "Patch", "Patch", "zz"), o("b6", "Crack", "Crack", "zz"),
			}},
			{Letter: "c", EN: "Genre", NL: "Genre", Options: []Option{
				o("c0", "Action", "Actie", "zz"), o("c1", "Adventure", "Avontuur", "zz"), o("c2", "Strategy", "Strategie", "zz"),
				o("c3", "Role-playing", "Rollenspel", "zz"), o("c4", "Simulation", "Simulatie", "zz"), o("c5", "Racing", "Racen", "zz"),
				o("c6", "Flying", "Vliegen", "zz"), o("c7", "Shooter", "Shooter", "zz"), o("c8", "Platform", "Platform", "zz"),
				o("c9", "Sport", "Sport", "zz"), o("c10", "Kids/youth", "Kinderen/jeugd", "zz"), o("c11", "Puzzle", "Puzzel", "zz"),
				o("c12", "Other", "Overig"), o("c13", "Board game", "Bordspel", "zz"), o("c14", "Cards", "Kaarten", "zz"),
				o("c15", "Education", "Educatief", "zz"), o("c16", "Music", "Muziek", "zz"), o("c17", "Family", "Familie", "zz"),
			}},
		}},
	{ID: CatApps, EN: "Applications", NL: "Applicaties",
		Types: []Option{o("zz", "All", "Alles")},
		Fields: []Field{
			{Letter: "a", EN: "Platform", NL: "Platform", Options: []Option{
				o("a0", "Windows", "Windows", "zz"), o("a1", "Macintosh", "Macintosh", "zz"), o("a2", "Linux", "Linux", "zz"),
				o("a3", "OS/2", "OS/2", "zz"), o("a4", "Windows Phone", "Windows Phone", "zz"), o("a5", "Navigation", "Navigatie", "zz"),
				o("a6", "iOS", "iOS", "zz"), o("a7", "Android", "Android", "zz"),
			}},
			{Letter: "b", EN: "Genre", NL: "Genre", Options: []Option{
				o("b0", "Audio", "Audio", "zz"), o("b1", "Video", "Video", "zz"), o("b2", "Graphics", "Grafisch", "zz"),
				o("b3", "CD/DVD tools", "CD/DVD-tools"), o("b4", "Media players", "Mediaspelers"), o("b5", "Rippers & encoders", "Rippers en encoders"),
				o("b6", "Plugins", "Plugins"), o("b7", "Database tools", "Databasetools"), o("b8", "E-mail", "E-mail"),
				o("b9", "Photo", "Foto", "zz"), o("b10", "Screensavers", "Schermbeveiligers"), o("b11", "Skins", "Skins"),
				o("b12", "Drivers", "Drivers"), o("b13", "Browsers", "Browsers"), o("b14", "Download managers", "Downloadmanagers"),
				o("b15", "Download", "Download", "zz"), o("b16", "Usenet", "Usenet"), o("b17", "RSS readers", "RSS-lezers"),
				o("b18", "FTP", "FTP"), o("b19", "Firewalls", "Firewalls"), o("b20", "Antivirus", "Antivirus"),
				o("b21", "Antispyware", "Antispyware"), o("b22", "Optimization", "Optimalisatie"), o("b23", "Security", "Beveiliging", "zz"),
				o("b24", "System", "Systeem", "zz"), o("b25", "Other", "Overig"), o("b26", "Educational", "Educatief", "zz"),
				o("b27", "Office", "Kantoor", "zz"), o("b28", "Internet", "Internet", "zz"), o("b29", "Communication", "Communicatie", "zz"),
				o("b30", "Development", "Ontwikkeling", "zz"), o("b31", "Spotnet", "Spotnet", "zz"),
			}},
		}},
}

// Subcats is a list of codes such as "a9", "b4", "z0".
type Subcats []string

// Has reports whether code is in the list.
func (s Subcats) Has(code string) bool {
	for _, c := range s {
		if c == code {
			return true
		}
	}
	return false
}

// Letter returns the codes for one letter.
func (s Subcats) Letter(l byte) []string {
	var out []string
	for _, c := range s {
		if len(c) > 1 && c[0] == l {
			out = append(out, c)
		}
	}
	return out
}

// String renders "|a9|b4|" for storage.
func (s Subcats) String() string {
	if len(s) == 0 {
		return ""
	}
	return "|" + strings.Join(s, "|") + "|"
}

// ParseSubcatString reverses String.
func ParseSubcatString(v string) Subcats {
	var out Subcats
	for _, p := range strings.Split(v, "|") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Subcats) add(code string) {
	if !s.Has(code) {
		*s = append(*s, code)
	}
}

func (s *Subcats) replace(old, new string) {
	if !s.Has(old) {
		return
	}
	out := Subcats{}
	for _, c := range *s {
		if c == old {
			if s.Has(new) {
				continue
			}
			c = new
		}
		out = append(out, c)
	}
	*s = out
}

var (
	eroticGenres = map[string]bool{"d23": true, "d24": true, "d25": true, "d26": true}
	seriesCodes  = map[string]bool{"b4": true, "d11": true}
	bookCodes    = map[string]bool{"a5": true, "a11": true}
	pictureCodes = map[string]bool{"a12": true, "a13": true}
)

func init() {
	for i := 72; i <= 89; i++ {
		eroticGenres["d"+strconv.Itoa(i)] = true
	}
}

// subcatZ guesses the type for spots that do not list one (older formats),
// following Spotweb's createSubcatZ.
func subcatZ(hcat int, s Subcats) string {
	switch hcat {
	case CatSound:
		return "z0"
	case CatImage:
	default:
		return ""
	}
	z := ""
	for _, c := range s {
		if c[0] != 'a' && c[0] != 'b' && c[0] != 'd' {
			continue
		}
		switch {
		case eroticGenres[c]:
			z = "z3"
		case seriesCodes[c]:
			z = "z1"
		case bookCodes[c]:
			z = "z2"
		case pictureCodes[c]:
			z = "z4"
		case z == "":
			z = "z0"
		}
	}
	return z
}

// normalize fills in the type and maps deprecated codes, as Spotweb does.
func normalize(hcat int, s Subcats) (Subcats, string) {
	z := ""
	for _, c := range s {
		if c[0] == 'z' {
			z = c
			break
		}
	}
	if z == "" {
		z = subcatZ(hcat, s)
		if z != "" {
			s.add(z)
		}
	}
	if hcat == CatImage && z == "z3" {
		s.replace("d23", "d75")
		s.replace("d24", "d74")
		s.replace("d25", "d73")
		s.replace("d26", "d72")
	}
	if hcat == CatImage && z == "z2" {
		s.replace("c1", "c11")
		s.replace("c2", "c11")
		s.replace("c6", "c11")
		s.replace("c3", "c10")
		s.replace("c4", "c10")
		s.replace("c7", "c10")
	}
	return s, z
}

// parseSubcatList parses "a09b04c00d05" or "a9b4c0d5d15" style lists.
func parseSubcatList(v string) Subcats {
	var out Subcats
	v = strings.ToLower(v)
	i := 0
	for i < len(v) {
		l := v[i]
		if l != 'a' && l != 'b' && l != 'c' && l != 'd' && l != 'z' {
			i++
			continue
		}
		j := i + 1
		for j < len(v) && v[j] >= '0' && v[j] <= '9' {
			j++
		}
		if j > i+1 {
			n, err := strconv.Atoi(v[i+1 : j])
			if err == nil {
				out.add(string(l) + strconv.Itoa(n))
			}
		}
		i = j
	}
	return out
}

// IsAdult reports whether a spot belongs to the erotica type.
func IsAdult(hcat int, z string) bool { return hcat == CatImage && z == "z3" }

// AnyErotic is the strict test for features that must never touch erotica
// (adding to Radarr or Sonarr): the erotica type or any erotic genre code,
// whatever type the spot claims.
func AnyErotic(hcat int, z string, subcats []string) bool {
	if IsAdult(hcat, z) {
		return true
	}
	if hcat != CatImage {
		return false
	}
	for _, c := range subcats {
		if eroticGenres[c] {
			return true
		}
	}
	return false
}

// TypeKey returns a stable key for the browse tree, e.g. "0z1" for series.
func TypeKey(hcat int, z string) string {
	if z == "" || hcat == CatGames || hcat == CatApps {
		return strconv.Itoa(hcat)
	}
	return strconv.Itoa(hcat) + z
}

// Newznab category numbers used by Spot++ (see Prowlarr's
// NewznabStandardCategory).
var NewznabCategories = []struct {
	ID     int
	Name   string
	Parent int
}{
	{1000, "Console", 0}, {1010, "Console/NDS", 1000}, {1020, "Console/PSP", 1000}, {1030, "Console/Wii", 1000},
	{1040, "Console/XBox", 1000}, {1050, "Console/XBox 360", 1000}, {1080, "Console/PS3", 1000}, {1090, "Console/Other", 1000},
	{1110, "Console/3DS", 1000}, {1140, "Console/XBox One", 1000}, {1180, "Console/PS4", 1000},
	{2000, "Movies", 0}, {2030, "Movies/SD", 2000}, {2040, "Movies/HD", 2000}, {2045, "Movies/UHD", 2000},
	{2050, "Movies/BluRay", 2000}, {2060, "Movies/3D", 2000},
	{3000, "Audio", 0}, {3010, "Audio/MP3", 3000}, {3030, "Audio/Audiobook", 3000}, {3040, "Audio/Lossless", 3000}, {3050, "Audio/Podcast", 3000},
	{4000, "PC", 0}, {4030, "PC/Mac", 4000}, {4040, "PC/Mobile-Other", 4000}, {4050, "PC/Games", 4000},
	{4060, "PC/Mobile-iOS", 4000}, {4070, "PC/Mobile-Android", 4000},
	{5000, "TV", 0}, {5030, "TV/SD", 5000}, {5040, "TV/HD", 5000}, {5045, "TV/UHD", 5000}, {5060, "TV/Sport", 5000},
	{5070, "TV/Anime", 5000}, {5080, "TV/Documentary", 5000},
	{6000, "XXX", 0}, {6010, "XXX/DVD", 6000}, {6020, "XXX/WMV", 6000}, {6030, "XXX/XviD", 6000}, {6040, "XXX/x264", 6000}, {6045, "XXX/UHD", 6000},
	{7000, "Books", 0}, {7010, "Books/Mags", 7000}, {7020, "Books/EBook", 7000}, {7030, "Books/Comics", 7000},
	{8000, "Other", 0}, {8010, "Other/Misc", 8000},
}

// NewznabCategory maps a spot to one Newznab category.
func NewznabCategory(hcat int, z string, s Subcats) int {
	has := s.Has
	anyOf := func(codes ...string) bool {
		for _, c := range codes {
			if has(c) {
				return true
			}
		}
		return false
	}
	switch hcat {
	case CatImage:
		switch z {
		case "z1": // series
			switch {
			case has("d29"):
				return 5070
			case has("d18"):
				return 5060
			case has("d6"):
				return 5080
			case has("a15"):
				return 5045
			case anyOf("a4", "a6", "a7", "a8", "a9", "a14"):
				return 5040
			case anyOf("a0", "a1", "a2", "a3", "a10"):
				return 5030
			}
			return 5000
		case "z2": // books
			switch {
			case has("d31"):
				return 7030
			case anyOf("d43", "d44"):
				return 7010
			}
			return 7020
		case "z3": // erotica
			switch {
			case has("a15"):
				return 6045
			case anyOf("a4", "a6", "a7", "a9", "a14"):
				return 6040
			case anyOf("a3", "a10"):
				return 6010
			case anyOf("a1", "a8"):
				return 6020
			case anyOf("a0", "a2"):
				return 6030
			}
			return 6000
		case "z4":
			return 8010
		default: // movies
			switch {
			case anyOf("a5", "a11"):
				return 7020
			case has("a15"):
				return 2045
			case has("a14"):
				return 2060
			case has("a6"):
				return 2050
			case anyOf("a4", "a7", "a8", "a9"):
				return 2040
			case anyOf("a0", "a1", "a2", "a3", "a10"):
				return 2030
			}
			return 2000
		}
	case CatSound:
		switch {
		case z == "z3":
			return 3030
		case z == "z2":
			return 3050
		case anyOf("a2", "a4", "a5", "a7", "a8", "c8"):
			return 3040
		case anyOf("a0", "a1", "a3", "a6"):
			return 3010
		}
		return 3000
	case CatGames:
		switch {
		case anyOf("a0", "a1", "a2"):
			return 4050
		case has("a5"):
			return 1020
		case has("a6"):
			return 1040
		case has("a7"):
			return 1050
		case has("a10"):
			return 1010
		case has("a11"):
			return 1030
		case has("a12"):
			return 1080
		case has("a16"):
			return 1110
		case has("a17"):
			return 1180
		case has("a18"):
			return 1140
		case anyOf("a3", "a4", "a8", "a9"):
			return 1090
		case has("a14"):
			return 4060
		case has("a15"):
			return 4070
		case has("a13"):
			return 4040
		}
		return 4050
	case CatApps:
		switch {
		case has("a1"):
			return 4030
		case has("a6"):
			return 4060
		case has("a7"):
			return 4070
		case anyOf("a4", "a5"):
			return 4040
		}
		return 4000
	}
	return 8010
}

// NewznabRange returns the inclusive range of spot categories a requested
// Newznab category covers: a parent (2000) covers 2000–2999.
func NewznabRange(cat int) (int, int) {
	if cat%1000 == 0 {
		return cat, cat + 999
	}
	return cat, cat
}

// OptionName returns the display name of a code in the given language.
func OptionName(hcat int, code, lang string) string {
	if hcat < 0 || hcat >= len(Catalog) {
		return code
	}
	hc := Catalog[hcat]
	if code != "" && code[0] == 'z' {
		for _, t := range hc.Types {
			if t.Code == code {
				return pick(t, lang)
			}
		}
		return code
	}
	for _, f := range hc.Fields {
		for _, op := range f.Options {
			if op.Code == code {
				return pick(op, lang)
			}
		}
	}
	return code
}

func pick(op Option, lang string) string {
	if lang == "en" {
		return op.EN
	}
	return op.NL
}

// SortCodes orders codes by letter and number.
func SortCodes(codes []string) {
	sort.Slice(codes, func(i, j int) bool {
		if codes[i][0] != codes[j][0] {
			return codes[i][0] < codes[j][0]
		}
		a, _ := strconv.Atoi(codes[i][1:])
		b, _ := strconv.Atoi(codes[j][1:])
		return a < b
	})
}
