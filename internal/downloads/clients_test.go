package downloads

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeSAB implements the parts of the SABnzbd API Spot++ uses.
func fakeSAB(t *testing.T, key string) (*httptest.Server, *[]string) {
	var added []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("output") != "json" {
			t.Error("no json output")
		}
		if q.Get("apikey") != key {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": false, "error": "API Key Incorrect"})
			return
		}
		switch q.Get("mode") {
		case "version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "4.4.1"})
		case "get_cats":
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": []string{"*", "movies", "tv"}})
		case "addfile":
			f, hdr, err := r.FormFile("name")
			if err != nil {
				t.Errorf("no file: %v", err)
				return
			}
			b, _ := io.ReadAll(f)
			added = append(added, hdr.Filename+"|"+q.Get("cat")+"|"+q.Get("nzbname")+"|"+string(b))
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "nzo_ids": []string{"SABnzbd_nzo_1"}})
		case "queue":
			_, _ = w.Write([]byte(`{"queue":{"slots":[{"nzo_id":"SABnzbd_nzo_1","status":"Downloading","percentage":"42"}]}}`))
		case "history":
			_, _ = w.Write([]byte(`{"history":{"slots":[{"nzo_id":"SABnzbd_nzo_0","status":"Failed","fail_message":"Out of retention"},{"nzo_id":"SABnzbd_nzo_9","status":"Extracting"}]}}`))
		}
	}))
	return srv, &added
}

func TestSABnzbd(t *testing.T) {
	ctx := context.Background()
	srv, added := fakeSAB(t, "k123")
	defer srv.Close()
	if _, _, err := (&SABnzbd{URL: srv.URL, APIKey: "fout"}).Test(ctx); err != ErrClientAuth {
		t.Fatalf("wrong key: %v", err)
	}
	s := &SABnzbd{URL: srv.URL + "/", APIKey: "k123"}
	v, cats, err := s.Test(ctx)
	if err != nil || v != "4.4.1" || strings.Join(cats, ",") != "movies,tv" {
		t.Fatalf("test: %v %v %v", v, cats, err)
	}
	ref, err := s.Add(ctx, []byte("<nzb/>"), "Film: deel 1", "movies")
	if err != nil || ref != "SABnzbd_nzo_1" {
		t.Fatal(ref, err)
	}
	if len(*added) != 1 || (*added)[0] != "Film_ deel 1.nzb|movies|Film: deel 1|<nzb/>" {
		t.Fatalf("added %v", *added)
	}
	st, err := s.States(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st["SABnzbd_nzo_1"].Status != StatusDownloading || st["SABnzbd_nzo_1"].Progress != 42 {
		t.Fatalf("queue %+v", st["SABnzbd_nzo_1"])
	}
	if st["SABnzbd_nzo_0"].Status != StatusFailed || st["SABnzbd_nzo_0"].Error != "Out of retention" || st["SABnzbd_nzo_9"].Status != StatusPostprocessing {
		t.Fatalf("history %+v", st)
	}
}

func TestNZBGet(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "nzbget" || p != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var res any
		switch req.Method {
		case "version":
			res = "21.1"
		case "config":
			res = []map[string]string{{"Name": "Category1.Name", "Value": "Movies"}, {"Name": "MainDir", "Value": "/x"}}
		case "append":
			b, _ := base64.StdEncoding.DecodeString(req.Params[1].(string))
			if string(b) != "<nzb/>" || req.Params[2] != "Movies" {
				t.Errorf("append params %v", req.Params)
			}
			res = 7
		case "listgroups":
			res = []map[string]any{{"NZBID": 7, "Status": "DOWNLOADING", "FileSizeMB": 200, "RemainingSizeMB": 50}}
		case "history":
			res = []map[string]any{{"NZBID": 3, "Status": "SUCCESS/ALL"}, {"NZBID": 4, "Status": "FAILURE/PAR"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": res})
	}))
	defer srv.Close()
	if _, _, err := (&NZBGet{URL: srv.URL, Username: "nzbget", Password: "x"}).Test(ctx); err != ErrClientAuth {
		t.Fatalf("auth: %v", err)
	}
	n := &NZBGet{URL: srv.URL, Username: "nzbget", Password: "pw"}
	if v, cats, err := n.Test(ctx); err != nil || v != "21.1" || len(cats) != 1 {
		t.Fatal(v, cats, err)
	}
	if ref, err := n.Add(ctx, []byte("<nzb/>"), "x", "Movies"); err != nil || ref != "7" {
		t.Fatal(ref, err)
	}
	st, err := n.States(ctx)
	if err != nil || st["7"].Progress != 75 || st["3"].Status != StatusCompleted || st["4"].Status != StatusFailed {
		t.Fatalf("%+v %v", st, err)
	}
}
