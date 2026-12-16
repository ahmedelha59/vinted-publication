package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestEndToEndCSV(t *testing.T) {
	var calls atomic.Int32
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(401)
			return
		}
		if n == 1 { // première requête : 503 pour tester le retry
			w.WriteHeader(503)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Errorf("body pas du JSON valide: %v\n%s", err, b)
		}
		got = append(got, m)
		w.WriteHeader(201)
		w.Write([]byte(`{"data":{"id":42}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	cfg := &Config{
		Source: SourceConfig{Type: "csv", Path: "articles.example.csv", PublishAtCol: "publish_at"},
		Target: TargetConfig{
			URL:     srv.URL,
			Headers: map[string]string{"Authorization": "Bearer secret"},
			Body:    `{"title": {{json .title}}, "content": {{json .content}}, "tags": {{json (split .tags ",")}}}`,
			IDField: "data.id",
		},
		StateFile: filepath.Join(dir, "state.json"),
	}
	cfg.defaults()

	if err := run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 { // l'article 3 est programmé en 2099
		t.Fatalf("attendu 2 publications, obtenu %d", len(got))
	}
	if got[0]["title"] != "Premier article" {
		t.Errorf("titre inattendu: %v", got[0]["title"])
	}
	st, _ := LoadState(cfg.StateFile)
	if st.Published["1"].RemoteID != "42" {
		t.Errorf("remote id non mémorisé: %+v", st.Published)
	}

	// 2e passage : rien ne doit être republié
	before := calls.Load()
	if err := run(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Error("doublon publié au 2e passage")
	}
}
