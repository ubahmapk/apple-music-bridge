package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestTracksAreReadOnceAndOnRequest(t *testing.T) {
	s, _, runs := setup(t)
	get := func(path string) {
		t.Helper()
		q := good()
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		r.RemoteAddr, r.Host = q.remote, q.host
		for k, v := range q.headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	for _, step := range []struct {
		path string
		want int
	}{
		{"/v1/tracks", 1},
		{"/v1/tracks", 1},
		{"/v1/tracks?refresh=true", 2},
		{"/v1/playlists", 3}, // its own cache
		{"/v1/tracks", 3},
	} {
		get(step.path)
		if got := runs(); got != step.want {
			t.Errorf("after %s the script ran %d times, want %d", step.path, got, step.want)
		}
	}
}
