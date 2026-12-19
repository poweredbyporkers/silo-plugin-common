package silotarget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlanHomeRowsSkipsTemplatesAndCoveredLibraries(t *testing.T) {
	libs := []NamedLibrary{{"1", "Movies"}, {"2", "TV (Lyn)"}, {"3", "template-tv"}, {"4", "Docs"}, {"5", "Anime"}}
	rows := []HomeRow{
		{Title: "Recently Added Movies", Libraries: []string{"1"}},
		{Title: "Whatever", Libraries: []string{"2"}},
		{Title: "recently added docs"},
	}
	got := PlanHomeRows(libs, rows)
	want := []bool{false, false, false, false, true}
	for i, a := range got {
		if a.Create != want[i] {
			t.Errorf("%s: create=%v reason=%q", a.Library.Name, a.Create, a.Reason)
		}
	}
	if got[4].Title != "Recently Added Anime" {
		t.Errorf("title %q", got[4].Title)
	}
}

func TestHomeRowsAndCreate(t *testing.T) {
	var posted map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			_ = jsonDecode(r, &posted)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		if r.URL.Query().Get("scope") != "home" {
			t.Errorf("scope %q", r.URL.Query().Get("scope"))
		}
		_, _ = w.Write([]byte(`{"items":[{"section_type":"continue_watching","title":"C","config":{}},{"section_type":"recently_added","title":"A","config":{"filter_library_ids":[16]}},{"section_type":"recently_added","title":"B","config":{"library_ids":[25]}}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "k", WithRequestGap(0))
	rows, err := c.HomeRows(context.Background())
	if err != nil || len(rows) != 2 || rows[0].Libraries[0] != "16" || rows[1].Libraries[0] != "25" {
		t.Fatalf("rows %+v err %v", rows, err)
	}
	if err := c.CreateHomeRow(context.Background(), "Recently Added X", "7"); err != nil {
		t.Fatal(err)
	}
	cfg := posted["config"].(map[string]any)["filter_library_ids"].([]any)
	if posted["section_type"] != "recently_added" || posted["scope"] != "home" || cfg[0].(float64) != 7 || posted["item_limit"].(float64) != 20 {
		t.Errorf("body %+v", posted)
	}
	if err := c.CreateHomeRow(context.Background(), "x", "abc"); err == nil {
		t.Error("non-numeric id accepted")
	}
}

func jsonDecode(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }
