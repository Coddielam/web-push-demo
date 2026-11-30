package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestFileStoreUpsertListDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "subs.json")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first := Subscription{Endpoint: "https://fcm.googleapis.com/wp/a", Keys: Keys{P256dh: "p", Auth: "a"}}
	if err := store.Upsert(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if err := store.Upsert(context.Background(), Subscription{Endpoint: "https://fcm.googleapis.com/wp/b", Keys: Keys{P256dh: "p", Auth: "a"}}); err != nil {
		t.Fatal(err)
	}
	updated := first
	updated.Keys.Auth = "rotated"
	if err := store.Upsert(context.Background(), updated); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	list, err := reopened.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("len = %d", len(list))
	}
	if list[0].Endpoint != first.Endpoint || list[0].Keys.Auth != "rotated" {
		t.Fatalf("first = %#v", list[0])
	}
	if list[0].CreatedAt.IsZero() || list[0].UpdatedAt.Before(list[0].CreatedAt) {
		t.Fatalf("timestamps = created %s updated %s", list[0].CreatedAt, list[0].UpdatedAt)
	}

	if err := reopened.Delete(context.Background(), first.Endpoint); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Delete(context.Background(), first.Endpoint); err != nil {
		t.Fatal(err)
	}
	list, err = reopened.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Endpoint != "https://fcm.googleapis.com/wp/b" {
		t.Fatalf("after delete = %#v", list)
	}
}

func TestOpenRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "subs.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("expected corrupt file to fail")
	}
}
