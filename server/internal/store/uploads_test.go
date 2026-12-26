package store

import (
	"context"
	"testing"

	"acorn/internal/domain"
)

// An earlier version of a page can come back, and must find its pictures.
func TestUploadOfAnEarlierPageVersionStays(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b := newBot(t, s, "ada")
	now := domain.Now()
	if err := s.CreateUpload(ctx, domain.Upload{ID: "up1", Name: "a.png", Path: "/x/a.png", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	p := domain.Page{ID: "p", BotID: b.ID, Name: "trip", Title: "Trip", Content: domain.Ptr("![](/api/uploads/up1)"), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := s.SavePage(ctx, p, "bot", nil); err != nil {
		t.Fatal(err)
	}
	p.Content, p.Version = domain.Ptr("no picture"), 2
	if err := s.SavePage(ctx, p, "bot", nil); err != nil {
		t.Fatal(err)
	}
	if path, err := s.DropUnusedUpload(ctx, "up1"); err != nil || path != "" {
		t.Fatalf("dropped %q %v", path, err)
	}
	if err := s.DeletePage(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if path, err := s.DropUnusedUpload(ctx, "up1"); err != nil || path != "/x/a.png" {
		t.Fatalf("kept, %q %v", path, err)
	}
}
