package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestUploadKeys(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	clock := newClock()
	k := NewKeys(db)
	k.now = clock.now
	_, key, _ := k.Create(ctx, "claude", false)
	_, reader, _ := k.Create(ctx, "reader", true)

	token, expires, err := k.CreateUpload(ctx, key.ID, "Fall 2026")
	if err != nil || !strings.HasPrefix(token, UploadPrefix) || !expires.Equal(clock.now().Add(UploadTTL)) {
		t.Fatalf("CreateUpload: %q %v %v", token, expires, err)
	}
	if strings.Contains(dump(t, db, "upload_keys"), token) {
		t.Fatal("the upload key is stored in the clear")
	}
	// An upload key is not an API key.
	if _, err := k.Authenticate(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Authenticate(upload key) = %v", err)
	}
	up, err := k.ClaimUpload(ctx, token)
	if err != nil || up.Key.ID != key.ID || up.Folder != "Fall 2026" {
		t.Fatalf("ClaimUpload: %+v %v", up, err)
	}
	// It works once.
	if _, err := k.ClaimUpload(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second claim: %v", err)
	}

	// An expired key is refused.
	token, _, _ = k.CreateUpload(ctx, key.ID, "")
	clock.advance(UploadTTL)
	if _, err := k.ClaimUpload(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}

	// A read-only key gets none.
	if _, _, err := k.CreateUpload(ctx, reader.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read-only: %v", err)
	}
	if _, err := k.Writable(ctx, reader.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Writable(read-only) = %v", err)
	}

	// Revoking a key ends its upload keys, and a call that comes after the
	// revoke makes none, so nothing is left for a new key that reuses the id.
	token, _, _ = k.CreateUpload(ctx, key.ID, "")
	if err := k.Revoke(ctx, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := k.ClaimUpload(ctx, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked: %v", err)
	}
	if _, _, err := k.CreateUpload(ctx, key.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("CreateUpload after revoke: %v", err)
	}
	var left int
	db.QueryRow(`SELECT count(*) FROM upload_keys WHERE key_id = ?`, key.ID).Scan(&left)
	if left != 0 {
		t.Fatalf("%d rows left for the revoked key", left)
	}

	// A key holds at most MaxOpenUploads unused ones. Expired ones free room.
	_, busy, _ := k.Create(ctx, "busy", false)
	for range MaxOpenUploads {
		if _, _, err := k.CreateUpload(ctx, busy.ID, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := k.CreateUpload(ctx, busy.ID, ""); !errors.Is(err, ErrTooManyUploads) {
		t.Fatalf("over the cap: %v", err)
	}
	clock.advance(UploadTTL)
	if _, _, err := k.CreateUpload(ctx, busy.ID, ""); err != nil {
		t.Fatalf("after expiry: %v", err)
	}
}
