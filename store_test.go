package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreFlow(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()

	u, err := s.CreateUser("BurritoFan", "fan@dealburrito.com", "secret123")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := s.CreateUser("burritofan", "other@dealburrito.com", "secret123"); err != ErrUserExists {
		t.Fatalf("expected ErrUserExists for case-insensitive username, got %v", err)
	}

	auth, err := s.Authenticate("fan@dealburrito.com", "secret123")
	if err != nil || auth.ID != u.ID {
		t.Fatalf("Authenticate failed: %v", err)
	}

	tok, _, err := s.CreateSession(u.ID)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sessUser, err := s.GetUserBySession(tok)
	if err != nil || sessUser == nil || sessUser.ID != u.ID {
		t.Fatalf("GetUserBySession failed: %v", err)
	}

	on, err := s.ToggleFollow(u.ID, "brand", "Apple")
	if err != nil || !on {
		t.Fatalf("ToggleFollow on: %v %v", on, err)
	}
	on, err = s.ToggleFollow(u.ID, "category", "tv")
	if err != nil || !on {
		t.Fatalf("ToggleFollow category: %v %v", on, err)
	}
	fs, err := s.GetFollows(u.ID)
	if err != nil || len(fs.Brands) != 1 || len(fs.Categories) != 1 {
		t.Fatalf("GetFollows unexpected: %+v %v", fs, err)
	}

	off, err := s.ToggleFollow(u.ID, "brand", "Apple")
	if err != nil || off {
		t.Fatalf("ToggleFollow off: %v %v", off, err)
	}

	if err := s.DeleteSession(tok); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	gone, err := s.GetUserBySession(tok)
	if err != nil || gone != nil {
		t.Fatalf("expected nil session after delete, got %+v %v", gone, err)
	}
}

func TestSyncScrapedDealsExpiration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "scrape.db")
	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()
	if err := s.InitScraperBucket(); err != nil {
		t.Fatalf("InitScraperBucket: %v", err)
	}

	past := time.Now().UTC().Add(-1 * time.Hour)
	future := time.Now().UTC().Add(4 * time.Hour)

	in := []ScrapedDeal{
		{ID: "dn:expired", Name: "Expired", Source: "DealNews", ExpiresAt: &past},
		{ID: "dn:active", Name: "Active DN", Source: "DealNews", ExpiresAt: &future},
		{ID: "woot:1", Name: "Woot Deal", Source: "Woot"},
	}
	added, _, _, err := s.SyncScrapedDeals(in, map[string]bool{"DealNews": true, "Woot": true})
	if err != nil || added != 2 {
		t.Fatalf("expected 2 added (1 expired skipped), got added=%d err=%v", added, err)
	}

	// Miss 1 for Woot (grace = 1)
	_, _, rem1, err := s.SyncScrapedDeals([]ScrapedDeal{
		{ID: "dn:active", Name: "Active DN", Source: "DealNews", ExpiresAt: &future},
	}, map[string]bool{"DealNews": true, "Woot": true})
	if err != nil || rem1 != 0 {
		t.Fatalf("expected 0 removed on 1st miss, got %d err=%v", rem1, err)
	}

	// Miss 2 for Woot -> pruned!
	_, _, rem2, err := s.SyncScrapedDeals([]ScrapedDeal{
		{ID: "dn:active", Name: "Active DN", Source: "DealNews", ExpiresAt: &future},
	}, map[string]bool{"DealNews": true, "Woot": true})
	if err != nil || rem2 != 1 {
		t.Fatalf("expected 1 removed on 2nd miss, got %d err=%v", rem2, err)
	}
}
