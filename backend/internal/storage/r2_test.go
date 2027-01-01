package storage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestSignedUploadConstraints(t *testing.T) {
	store, err := NewR2Store(R2Config{"https://storage.invalid", "private", "test", "test"})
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

func TestCopyUsesVerifiedSource(t *testing.T) {
	const etag = `"source-etag"`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/private/staging/src":
			w.Header().Set("Content-Length", "123")
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("ETag", etag)
		case r.Method == http.MethodPut && r.URL.Path == "/private/videos/dest":
			if r.Header.Get("X-Amz-Copy-Source") != "private/staging/src" || r.Header.Get("X-Amz-Copy-Source-If-Match") != etag {
				t.Error("copy must match the object inspected by HEAD")
			}
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<CopyObjectResult><ETag>"dest-etag"</ETag></CopyObjectResult>`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	store, err := NewR2Store(R2Config{server.URL, "private", "test", "test"})
	if err != nil {
		t.Fatal(err)
	}
	head, err := store.Head(t.Context(), "staging/src")
	if err != nil || head.SizeBytes != 123 || head.ContentType != "video/mp4" || head.ETag != etag {
		t.Fatalf("HEAD returned %+v, %v", head, err)
	}
	if err := store.Copy(t.Context(), "staging/src", "videos/dest", head.ETag); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryPaginationAndPermission(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.Method == http.MethodDelete {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, "<Error><Code>AccessDenied</Code></Error>")
			return
		}
		q := r.URL.Query()
		if q.Get("prefix") != "staging/" || q.Get("list-type") != "2" {
			t.Error("wrong prefix or operation")
		}
		switch q.Get("continuation-token") {
		case "":
			_, _ = io.WriteString(w, "<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>second</NextContinuationToken><Contents><Key>staging/one</Key><Size>17</Size></Contents></ListBucketResult>")
		case "second":
			_, _ = io.WriteString(w, "<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>")
		default:
			_, _ = io.WriteString(w, "<ListBucketResult><IsTruncated>true</IsTruncated></ListBucketResult>")
		}
	}))
	defer server.Close()
	store, err := NewR2Store(R2Config{server.URL, "private", "test", "test"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.List(t.Context(), "staging/", "")
	if err != nil || page.Next != "second" || len(page.Objects) != 1 || page.Objects[0].Size != 17 {
		t.Fatal(page, err)
	}
	last, err := store.List(t.Context(), "staging/", page.Next)
	if err != nil || last.Next != "" {
		t.Fatal(last, err)
	}
	if _, err := store.List(t.Context(), "staging/", "bad"); !errors.Is(err, ErrIncomplete) {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "staging/one"); !errors.Is(err, ErrPermission) {
		t.Fatal(err)
	}
}
