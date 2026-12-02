package search

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	q := Parse(`Spangas "seizoen één" -cam poster:Teemong >4gb <10,5gb Café`)
	if !reflect.DeepEqual(q.Terms, []string{"spangas", "café"}) {
		t.Fatalf("terms %v", q.Terms)
	}
	if !reflect.DeepEqual(q.Phrases, []string{"seizoen één"}) || !reflect.DeepEqual(q.Not, []string{"cam"}) {
		t.Fatalf("phrases %v not %v", q.Phrases, q.Not)
	}
	if q.Poster != "Teemong" || q.MinSize != 4<<30 || q.MaxSize != int64(10.5*float64(1<<30)) {
		t.Fatalf("%+v", q)
	}
	q = Parse(`blender-2160p "unterminated phrase`)
	if !reflect.DeepEqual(q.Terms, []string{"blender", "2160p"}) || !reflect.DeepEqual(q.Phrases, []string{"unterminated phrase"}) {
		t.Fatalf("%+v", q)
	}
	q = Parse(`poster:"Retro Spot" a-b`)
	if q.Poster != "Retro Spot" || !reflect.DeepEqual(q.Terms, []string{"a", "b"}) {
		t.Fatalf("%+v", q)
	}
}

func TestMatchBuilders(t *testing.T) {
	if got := TriMatch([]string{"title"}, `pan"gas`); got != `{title}: ("pan""gas")` {
		t.Fatal(got)
	}
	if got := WordMatch([]string{"title", "description"}, "nl"); got != `{title description}: ("nl"*)` {
		t.Fatal(got)
	}
}

func TestSnippet(t *testing.T) {
	text := "Dit is een lange omschrijving met Nederlandse ondertitels en nog veel meer tekst daarna die we niet tonen."
	got := Snippet(text, []string{"ondertitels"}, 40)
	if got == "" || !contains(got, "ondertitels") {
		t.Fatalf("snippet %q", got)
	}
	if Snippet(text, []string{"spangas"}, 40) != "" {
		t.Fatal("snippet for absent term")
	}
	if got := Snippet("Één café", []string{"cafe"}, 40); !contains(got, "café") {
		t.Fatalf("diacritics %q", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && (indexOf(s, sub) >= 0))
}
func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
