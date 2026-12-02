package main

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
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

func TestClearLegacyScrapedDeals(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	s, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer s.Close()

	// Seed a user + follow plus legacy scraped_deals entries.
	u, err := s.CreateUser("Keeper", "keeper@dealburrito.com", "secret123")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := s.ToggleFollow(u.ID, "brand", "Bose"); err != nil {
		t.Fatalf("ToggleFollow: %v", err)
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bktLegacyScrapedDeals)
		if err != nil {
			return err
		}
		if err := b.Put([]byte("sd:1"), []byte(`{"n":"Old Scraped"}`)); err != nil {
			return err
		}
		return b.Put([]byte("bb:2"), []byte(`{"n":"Old Woot"}`))
	})
	if err != nil {
		t.Fatalf("seed legacy bucket: %v", err)
	}

	removed, err := s.ClearLegacyScrapedDeals()
	if err != nil {
		t.Fatalf("ClearLegacyScrapedDeals: %v", err)
	}
	if removed != 2 {
		t.Fatalf("expected 2 legacy records removed, got %d", removed)
	}

	// Ensure user and follows remained completely intact.
	auth, err := s.Authenticate("Keeper", "secret123")
	if err != nil || auth.ID != u.ID {
		t.Fatalf("user damaged after cleanup: %v", err)
	}
	fs, err := s.GetFollows(u.ID)
	if err != nil || len(fs.Brands) != 1 || fs.Brands[0] != "Bose" {
		t.Fatalf("follows damaged after cleanup: %+v %v", fs, err)
	}
}

func TestAmazonComplianceAndCatalog(t *testing.T) {
	rawDeals, err := embeddedFS.ReadFile("data/deals.json")
	if err != nil {
		t.Fatalf("read deals.json: %v", err)
	}
	rawStr := string(rawDeals)
	forbiddenRaw := []string{
		"m.media-amazon.com",
		"cdn.bensbargains.com",
		"d.dlnws.com",
		"static.slickdealscdn.com",
		"smartvaluecho-20",
		"/s?k=",
		"$",
		"% off",
	}
	for _, bad := range forbiddenRaw {
		if strings.Contains(strings.ToLower(rawStr), strings.ToLower(bad)) {
			t.Fatalf("deals.json contains forbidden pre-API content %q", bad)
		}
	}

	cat, err := LoadCatalog(rawDeals)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	if cat.TotalDeals < 90 {
		t.Fatalf("expected >=90 curated deals, got %d", cat.TotalDeals)
	}
	if len(cat.Depts) != 17 {
		t.Fatalf("expected 17 populated categories, got %d", len(cat.Depts))
	}

	deptSum := 0
	for _, dep := range cat.Depts {
		deptSum += dep.Count
	}
	if deptSum != cat.TotalDeals {
		t.Fatalf("orphan categories detected: sum(depts)=%d total=%d", deptSum, cat.TotalDeals)
	}

	for _, d := range cat.Deals {
		if !validASINRe.MatchString(d.ASIN) {
			t.Fatalf("invalid ASIN %q on %q", d.ASIN, d.Name)
		}
		wantPrefix := "https://www.amazon.com/dp/" + d.ASIN + "?tag="
		if !strings.HasPrefix(d.URL, wantPrefix) {
			t.Fatalf("unexpected affiliate URL %q", d.URL)
		}
		if d.APIImage != "" || d.APIPrice != "" {
			t.Fatalf("pre-API deal should not carry API image/price: %+v", d)
		}
	}

	// Verify 24h TTL enforcement on Creators API offers.
	now := time.Now().UTC()
	offers := map[string]LiveOffer{
		cat.Deals[0].ASIN: {Price: "$99.00", ImageURL: "https://example.com/fresh.jpg", FetchedAt: now.Add(-2 * time.Hour)},
		cat.Deals[1].ASIN: {Price: "$49.00", ImageURL: "https://example.com/stale.jpg", FetchedAt: now.Add(-25 * time.Hour)},
	}
	merged := ApplyLiveOffers(cat, offers, now)
	if merged.DealByASIN[cat.Deals[0].ASIN].APIPrice != "$99.00" || merged.DealByASIN[cat.Deals[0].ASIN].PriceAsOf == "" {
		t.Fatalf("expected fresh offer to apply with timestamp")
	}
	if merged.DealByASIN[cat.Deals[1].ASIN].APIPrice != "" || merged.DealByASIN[cat.Deals[1].ASIN].APIImage != "" {
		t.Fatalf("expected stale (>24h) offer to be dropped")
	}

	// Verify 10+ original guides and valid related ASINs.
	guides := GetGuides()
	if len(guides) < 10 {
		t.Fatalf("Amazon Associates review recommends >=10 original articles, got %d", len(guides))
	}
	for _, g := range guides {
		if len(g.Sections) < 2 {
			t.Fatalf("guide %q too short", g.Slug)
		}
		for _, asin := range g.RelatedASINs {
			if _, ok := cat.DealByASIN[asin]; !ok {
				t.Fatalf("guide %q references unknown ASIN %q", g.Slug, asin)
			}
		}
	}
}

func TestPublicRoutesAndPolicyCopy(t *testing.T) {
	rawDeals, err := embeddedFS.ReadFile("data/deals.json")
	if err != nil {
		t.Fatalf("read deals.json: %v", err)
	}
	cat, err := LoadCatalog(rawDeals)
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	store, err := OpenStore(filepath.Join(t.TempDir(), "http.db"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()

	funcMap := template.FuncMap{
		"json":        func(v any) (template.JS, error) { return template.JS("{}"), nil },
		"catIcon":     func(dept string) template.HTML { return template.HTML(categoryIconSVG(dept)) },
		"catTint":     categoryTint,
		"inSlice":     func(list []string, target string) bool { return false },
		"firstDeals":  func(list []Deal, n int) []Deal { return list[:min(len(list), n)] },
		"firstGuides": func(list []Guide, n int) []Guide { return list[:min(len(list), n)] },
		"add":         func(a, b int) int { return a + b },
	}
	tmpl, err := template.New("").Funcs(funcMap).ParseFS(embeddedFS, "templates/*.html")
	if err != nil {
		t.Fatalf("parse templates: %v", err)
	}

	app := &App{
		baseCatalog: cat,
		catalog:     cat,
		creatorsAPI: LoadCreatorsAPIConfig(),
		guides:      GetGuides(),
		infoPages:   GetInfoPages(),
		store:       store,
		tmpl:        tmpl,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", app.handleHome)
	mux.HandleFunc("GET /robots.txt", app.handleRobots)
	mux.HandleFunc("GET /sitemap.xml", app.handleSitemap)
	mux.HandleFunc("GET /api/status", app.handleStatus)
	mux.HandleFunc("GET /category/{key}", app.handleCategory)
	mux.HandleFunc("GET /guides", app.handleGuidesIndex)
	mux.HandleFunc("GET /guides/{slug}", app.handleGuideDetail)
	mux.HandleFunc("GET /about", app.handleInfoPage("about"))
	mux.HandleFunc("GET /disclosure", app.handleInfoPage("disclosure"))
	mux.HandleFunc("GET /privacy", app.handleInfoPage("privacy"))
	mux.HandleFunc("GET /terms", app.handleInfoPage("terms"))
	mux.HandleFunc("GET /contact", app.handleInfoPage("contact"))
	mux.HandleFunc("GET /login", app.handleAuthPage("login"))
	mux.HandleFunc("GET /signup", app.handleAuthPage("signup"))

	routes := []string{
		"/",
		"/robots.txt",
		"/sitemap.xml",
		"/api/status",
		"/guides",
		"/guides/how-to-spot-fake-amazon-markdowns",
		"/category/kitchen",
		"/category/smarthome",
		"/about",
		"/disclosure",
		"/privacy",
		"/terms",
		"/contact",
		"/login",
		"/signup",
	}

	for _, route := range routes {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, route, nil)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d, want 200", route, rec.Code)
		}
		body := rec.Body.String()
		lower := strings.ToLower(body)
		if strings.Contains(lower, "supports the site") {
			t.Fatalf("GET %s contains prohibited Amazon support-solicitation wording", route)
		}
		if strings.Contains(lower, "m.media-amazon.com") {
			t.Fatalf("GET %s contains unauthorized Amazon image URL", route)
		}
		if route == "/" {
			if !strings.Contains(body, "As an Amazon Associate I earn from qualifying purchases.") {
				t.Fatalf("homepage missing verbatim Amazon Associate disclosure")
			}
			if !strings.Contains(body, `rel="canonical"`) {
				t.Fatalf("homepage missing canonical tag")
			}
			if !strings.Contains(body, "https://dealburrito.com/assets/dealburrito-horizontal-tagline.png") {
				t.Fatalf("homepage og:image must be absolute URL")
			}
		}
	}
}
