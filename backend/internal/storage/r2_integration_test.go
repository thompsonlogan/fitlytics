package storage

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPrivateR2Upload(t *testing.T) {
	if os.Getenv("TEST_R2_BUCKET") == "" {
		t.Skip("requires an isolated TEST_R2_BUCKET")
	}
	store, err := NewR2Store(R2Config{
		Endpoint: os.Getenv("TEST_R2_ENDPOINT"), Bucket: os.Getenv("TEST_R2_BUCKET"),
		AccessKeyID: os.Getenv("TEST_R2_ACCESS_KEY_ID"), SecretAccessKey: os.Getenv("TEST_R2_SECRET_ACCESS_KEY"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	id := uuid.NewString()
	source := "staging/" + id + "/test"
	destination := "videos/" + id + "/test.mp4"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, key := range []string{source, destination} {
			if err := store.Delete(ctx, key); err != nil {
				t.Errorf("clean up synthetic object %s", key)
			}
		}
	})
	const mime = "video/mp4"
	grant, err := store.PresignPut(ctx, source, mime, 3, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	put := func(data, ct, condition string, want int) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, grant.URL, bytes.NewBufferString(data))
		if err != nil {
			t.Fatal("invalid PUT request")
		}
		req.Header.Set("Content-Type", ct)
		if condition != "" {
			req.Header.Set("If-None-Match", condition)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal("PUT transport failed")
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("PUT returned %d, want %d", res.StatusCode, want)
		}
	}
	put("abcd", mime, "*", 403)
	put("ab", mime, "*", 403)
	put("abc", "video/webm", "*", 403)
	put("abc", mime, "", 403)
	put("abc", mime, "*", 200)
	put("xyz", mime, "*", 412)
	head, err := store.Head(ctx, source)
	if err != nil || head.SizeBytes != 3 || head.ContentType != mime || head.ETag == "" {
		t.Fatal("unexpected staging metadata")
	}
	if !errors.Is(store.Copy(ctx, source, destination, `"00000000000000000000000000000000"`), ErrSourceChanged) {
		t.Fatal("expected conditional copy rejection")
	}
	if err := store.Copy(ctx, source, destination, head.ETag); err != nil {
		t.Fatal("conditional copy failed")
	}
	copied, err := store.Head(ctx, destination)
	if err != nil || copied.SizeBytes != 3 || copied.ContentType != mime {
		t.Fatal("unexpected destination metadata")
	}
}
