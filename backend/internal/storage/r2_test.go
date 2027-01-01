package storage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestSignedUploadConstraints(t *testing.T) {
	store, err := NewR2Store(R2Config{"https://test.r2.cloudflarestorage.com", "private", "test", "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.PresignPut(t.Context(), "videos/permanent", "video/mp4", 123, time.Now().Add(time.Minute)); err == nil {
		t.Fatal("signed a permanent key")
	}
	if _, err := store.PresignPut(t.Context(), "staging/test/key", "video/mp4", 123, time.Now()); err == nil {
		t.Fatal("signed an expired grant")
	}
	grant, err := store.PresignPut(context.Background(), "staging/test/key", "video/mp4", 123, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(grant.URL)
	if err != nil {
		t.Fatal("invalid URL")
	}
	if u.Query().Get("X-Amz-SignedHeaders") != "content-length;content-type;host;if-none-match" || grant.Headers["If-None-Match"] != "*" || grant.Headers["Content-Length"] != "123" || grant.Headers["Content-Type"] != "video/mp4" {
		t.Fatal("unexpected signed PUT constraints")
	}
}

func TestConditionalCopy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/private/videos/dest" || r.Header.Get("X-Amz-Copy-Source") != "private/staging/src" || r.Header.Get("X-Amz-Copy-Source-If-Match") != `"etag"` {
			t.Error("missing source constraint")
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusPreconditionFailed)
		_, _ = w.Write([]byte("<Error><Code>PreconditionFailed</Code></Error>"))
	}))
	defer server.Close()
	store, err := NewR2Store(R2Config{server.URL, "private", "test", "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Copy(t.Context(), "staging/src", "videos/dest", `"etag"`); !errors.Is(err, ErrSourceChanged) {
		t.Fatal(err)
	}
}
