package search

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hyttechat.com/hytte/pkg/client"
	"hyttechat.com/hytte/pkg/e2e"
)

func TestEncryptedSearchIndexRoundTripAndFilters(t *testing.T) {
	id, err := e2e.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	id.KeyID = 7

	cachePath := filepath.Join(t.TempDir(), "search.enc")
	idx := Open(cachePath, id)
	now := time.Now()
	idx.Add(&client.Message{
		ID: 1, Channel: 1, Author: "alice", Time: now.Add(-2 * time.Minute),
		Text: "Deploying v1.5 to staging now",
	}, "deploys")
	idx.Add(&client.Message{
		ID: 2, Channel: 2, Parent: 1, Author: "bob", Time: now.Add(-1 * time.Minute),
		Text:        "Attached the deploy report",
		Attachments: []e2e.Attachment{{Name: "report.txt", Size: 42}},
	}, "general")
	if err := idx.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Verify file on disk holds only ciphertext (zero plaintext leakage).
	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "staging") || strings.Contains(string(raw), "report") {
		t.Fatal("encrypted search index leaked plaintext on disk")
	}

	// Re-open with the same identity.
	idx2 := Open(cachePath, id)
	if idx2.Count() != 2 {
		t.Fatalf("reloaded count = %d, want 2", idx2.Count())
	}

	hits := idx2.Search("deploy", 10)
	if len(hits) != 2 || hits[0].ID != 2 || hits[1].ID != 1 {
		t.Fatalf("expected newest-first [2, 1], got %+v", hits)
	}
	if h := idx2.Search("from:alice in:deploys staging", 10); len(h) != 1 || h[0].ID != 1 {
		t.Fatalf("filtered search = %+v", h)
	}
	if h := idx2.Search("has:file is:thread", 10); len(h) != 1 || h[0].ID != 2 {
		t.Fatalf("has:file is:thread = %+v", h)
	}

	// Different identity key must not decrypt the cache.
	other, err := e2e.GenerateIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other.KeyID = 7
	idxWrong := Open(cachePath, other)
	if idxWrong.Count() != 0 {
		t.Fatalf("wrong identity decrypted %d docs", idxWrong.Count())
	}
}
