package main

import (
	"context"
	"embed"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed static templates data/deals.json
var embeddedFS embed.FS

const sessionCookie = "db_session"

type contextKey string

const userContextKey contextKey = "user"

type App struct {
	mu          sync.RWMutex
	baseCatalog *Catalog
	catalog     *Catalog
	creatorsAPI CreatorsAPIConfig
	guides      []Guide
	infoPages   map[string]InfoPage
	store       *Store
	tmpl        *template.Template
}

func (a *App) getCatalog() *Catalog {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.catalog
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "dealburrito.db"
	}

	rawDeals, err := embeddedFS.ReadFile("data/deals.json")
	if err != nil {
		log.Fatalf("read embedded deals.json: %v", err)
	}
	catalog, err := LoadCatalog(rawDeals)
	if err != nil {
		log.Fatalf("load catalog: %v", err)
	}

	store, err := OpenStore(dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer store.Close()

	// Purge any legacy third-party scraped deals from earlier versions without
	// affecting user accounts, sessions, or follows.
	if _, err := store.ClearLegacyScrapedDeals(); err != nil {
		log.Printf("clear legacy scraped deals: %v", err)
	}

	funcMap := template.FuncMap{
		"json": func(v any) (template.JS, error) {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			s := strings.ReplaceAll(string(b), "<", `\u003c`)
			return template.JS(s), nil
		},
		"catIcon": func(dept string) template.HTML {
			return template.HTML(categoryIconSVG(dept))
		},
		"catTint": categoryTint,
		"inSlice": func(list []string, target string) bool {
			for _, s := range list {
				if s == target {
					return true
				}
			}
			return false
		},
		"firstDeals": func(list []Deal, n int) []Deal {
			if len(list) <= n {
				return list
			}
			return list[:n]
		},
		"firstGuides": func(list []Guide, n int) []Guide {
			if len(list) <= n {
				return list
			}
			return list[:n]
		},
		"add": func(a, b int) int { return a + b },
	}

	tmpl, err := template.New("").Funcs(funcMap).ParseFS(embeddedFS, "templates/*.html")
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}

	app := &App{
		baseCatalog: catalog,
		catalog:     catalog,
		creatorsAPI: LoadCreatorsAPIConfig(),
		guides:      GetGuides(),
		infoPages:   GetInfoPages(),
		store:       store,
		tmpl:        tmpl,
	}

	staticSub, err := fs.Sub(embeddedFS, "static")
	if err != nil {
		log.Fatalf("static sub fs: %v", err)
	}
	staticServer := http.FileServer(http.FS(staticSub))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /robots.txt", app.handleRobots)
	mux.HandleFunc("GET /sitemap.xml", app.handleSitemap)
	mux.HandleFunc("GET /api/status", app.handleStatus)

	mux.HandleFunc("GET /", app.handleHome)
	mux.HandleFunc("GET /category/{key}", app.handleCategory)
	mux.HandleFunc("GET /guides", app.handleGuidesIndex)
	mux.HandleFunc("GET /guides/{slug}", app.handleGuideDetail)

	mux.HandleFunc("GET /about", app.handleInfoPage("about"))
	mux.HandleFunc("GET /disclosure", app.handleInfoPage("disclosure"))
	mux.HandleFunc("GET /privacy", app.handleInfoPage("privacy"))
	mux.HandleFunc("GET /terms", app.handleInfoPage("terms"))
	mux.HandleFunc("GET /contact", app.handleInfoPage("contact"))

	mux.HandleFunc("GET /following", app.handleFollowing)
	mux.HandleFunc("GET /login", app.handleAuthPage("login"))
	mux.HandleFunc("GET /signup", app.handleAuthPage("signup"))
	mux.HandleFunc("POST /login", app.handleLogin)
	mux.HandleFunc("POST /signup", app.handleSignup)
	mux.HandleFunc("POST /logout", app.handleLogout)
	mux.HandleFunc("GET /api/me", app.handleMe)
	mux.HandleFunc("POST /api/follow", app.handleFollow)

	mux.Handle("GET /assets/", staticServer)
	mux.HandleFunc("GET /favicon.svg", staticServer.ServeHTTP)
	mux.HandleFunc("GET /favicon.png", staticServer.ServeHTTP)
	mux.HandleFunc("GET /favicon-32.png", staticServer.ServeHTTP)
	mux.HandleFunc("GET /icon-512.png", staticServer.ServeHTTP)
	mux.HandleFunc("GET /apple-touch-icon-180.png", staticServer.ServeHTTP)

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           app.withSession(app.withSecurityHeaders(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("DealBurrito listening on http://localhost:%s (%d curated picks, %d buying guides, creatorsAPI=%v)",
			port, catalog.TotalDeals, len(app.guides), app.creatorsAPI.Enabled())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func (a *App) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func (a *App) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var user *User
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			if u, err := a.store.GetUserBySession(c.Value); err == nil {
				user = u
			}
		}
		ctx := context.WithValue(r.Context(), userContextKey, user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentUser(r *http.Request) *User {
	u, _ := r.Context().Value(userContextKey).(*User)
	return u
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") ||
		strings.Contains(r.Header.Get("Content-Type"), "application/json")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *App) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})
}

func (a *App) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	cat := a.getCatalog()
	mode := "editorial_compliant"
	if a.creatorsAPI.Enabled() {
		mode = "creators_api"
	}
	writeJSON(w, http.StatusOK, CatalogStatus{
		Mode:               mode,
		CreatorsAPIEnabled: a.creatorsAPI.Enabled(),
		AssociateTag:       a.creatorsAPI.AssociateTag,
		ActiveProducts:     cat.TotalDeals,
		Categories:         len(cat.Depts),
		Guides:             len(a.guides),
		CheckedAt:          time.Now().UTC(),
	})
}

func (a *App) handleRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("User-agent: *\nAllow: /\nDisallow: /login\nDisallow: /signup\nDisallow: /following\nDisallow: /api/\n\nSitemap: " + SiteBaseURL + "/sitemap.xml\n"))
}

type xmlURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	Xmlns   string   `xml:"xmlns,attr"`
	URLs    []xmlURL `xml:"url"`
}

type xmlURL struct {
	Loc        string `xml:"loc"`
	LastMod    string `xml:"lastmod,omitempty"`
	ChangeFreq string `xml:"changefreq,omitempty"`
	Priority   string `xml:"priority,omitempty"`
}

func (a *App) handleSitemap(w http.ResponseWriter, r *http.Request) {
	cat := a.getCatalog()
	today := time.Now().UTC().Format("2006-01-02")
	urls := []xmlURL{
		{Loc: SiteBaseURL + "/", LastMod: today, ChangeFreq: "weekly", Priority: "1.0"},
		{Loc: SiteBaseURL + "/guides", LastMod: today, ChangeFreq: "weekly", Priority: "0.9"},
	}
	for _, g := range a.guides {
		urls = append(urls, xmlURL{
			Loc:        SiteBaseURL + "/guides/" + g.Slug,
			LastMod:    g.PublishedISO,
			ChangeFreq: "monthly",
			Priority:   "0.8",
		})
	}
	for _, d := range cat.Depts {
		urls = append(urls, xmlURL{
			Loc:        SiteBaseURL + "/category/" + d.Key,
			LastMod:    today,
			ChangeFreq: "weekly",
			Priority:   "0.8",
		})
	}
	for _, slug := range []string{"about", "disclosure", "privacy", "terms", "contact"} {
		urls = append(urls, xmlURL{
			Loc:        SiteBaseURL + "/" + slug,
			LastMod:    today,
			ChangeFreq: "monthly",
			Priority:   "0.4",
		})
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(xmlURLSet{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs:  urls,
	})
}

func (a *App) userFollows(r *http.Request) (*User, FollowSet) {
	user := currentUser(r)
	follows := FollowSet{Brands: []string{}, Categories: []string{}, Deals: []string{}}
	if user != nil {
		if f, err := a.store.GetFollows(user.ID); err == nil {
			follows = f
		}
	}
	return user, follows
}

func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	user, follows := a.userFollows(r)
	cat := a.getCatalog()

	jsonLD := map[string]any{
		"@context": "https://schema.org",
		"@graph": []any{
			map[string]any{
				"@type":       "Organization",
				"name":        "DealBurrito",
				"url":         SiteBaseURL,
				"logo":        SiteBaseURL + "/assets/dealburrito-horizontal-tagline.png",
				"description": "Independent shopping guides and hand-picked Amazon product recommendations across 17 everyday categories.",
			},
			map[string]any{
				"@type":       "WebSite",
				"name":        "DealBurrito",
				"url":         SiteBaseURL,
				"description": "Curated Amazon product picks and original buying guides without fake markdowns.",
			},
		},
	}

	data := struct {
		Catalog    *Catalog
		Guides     []Guide
		User       *User
		Follows    FollowSet
		SiteBase   string
		Canonical  string
		JSONLD     any
	}{
		Catalog:   cat,
		Guides:    a.guides,
		User:      user,
		Follows:   follows,
		SiteBase:  SiteBaseURL,
		Canonical: SiteBaseURL + "/",
		JSONLD:    jsonLD,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
		log.Printf("render index: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleCategory(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.PathValue("key"))
	cat := a.getCatalog()
	dept, ok := cat.DeptByKey[key]
	if !ok {
		http.NotFound(w, r)
		return
	}
	user, follows := a.userFollows(r)
	deals := cat.DealsInDept(key)
	relatedGuides := GuidesForCategory(key)

	canonical := SiteBaseURL + "/category/" + dept.Key
	jsonLD := map[string]any{
		"@context": "https://schema.org",
		"@graph": []any{
			map[string]any{
				"@type":       "CollectionPage",
				"name":        dept.Name + " Picks — DealBurrito",
				"description": dept.Desc,
				"url":         canonical,
			},
			map[string]any{
				"@type": "BreadcrumbList",
				"itemListElement": []any{
					map[string]any{"@type": "ListItem", "position": 1, "name": "Home", "item": SiteBaseURL + "/"},
					map[string]any{"@type": "ListItem", "position": 2, "name": dept.Name, "item": canonical},
				},
			},
		},
	}

	data := struct {
		Catalog       *Catalog
		Dept          Dept
		Deals         []Deal
		RelatedGuides []Guide
		User          *User
		Follows       FollowSet
		SiteBase      string
		Canonical     string
		JSONLD        any
	}{
		Catalog:       cat,
		Dept:          dept,
		Deals:         deals,
		RelatedGuides: relatedGuides,
		User:          user,
		Follows:       follows,
		SiteBase:      SiteBaseURL,
		Canonical:     canonical,
		JSONLD:        jsonLD,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "category.html", data); err != nil {
		log.Printf("render category: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleGuidesIndex(w http.ResponseWriter, r *http.Request) {
	user, _ := a.userFollows(r)
	cat := a.getCatalog()
	canonical := SiteBaseURL + "/guides"

	jsonLD := map[string]any{
		"@context": "https://schema.org",
		"@type":    "CollectionPage",
		"name":     "Buying Guides & Shopping Tips — DealBurrito",
		"url":      canonical,
	}

	data := struct {
		Catalog   *Catalog
		Guides    []Guide
		User      *User
		SiteBase  string
		Canonical string
		JSONLD    any
	}{
		Catalog:   cat,
		Guides:    a.guides,
		User:      user,
		SiteBase:  SiteBaseURL,
		Canonical: canonical,
		JSONLD:    jsonLD,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "guides.html", data); err != nil {
		log.Printf("render guides: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleGuideDetail(w http.ResponseWriter, r *http.Request) {
	slug := strings.TrimSpace(r.PathValue("slug"))
	guide, ok := GuideBySlug(slug)
	if !ok {
		http.NotFound(w, r)
		return
	}
	user, _ := a.userFollows(r)
	cat := a.getCatalog()
	picks := cat.DealsByASINs(guide.RelatedASINs)

	var moreGuides []Guide
	for _, g := range a.guides {
		if g.Slug != guide.Slug {
			moreGuides = append(moreGuides, g)
			if len(moreGuides) >= 3 {
				break
			}
		}
	}

	canonical := SiteBaseURL + "/guides/" + guide.Slug
	jsonLD := map[string]any{
		"@context": "https://schema.org",
		"@graph": []any{
			map[string]any{
				"@type":         "Article",
				"headline":      guide.Title,
				"description":   guide.MetaDesc,
				"datePublished": guide.PublishedISO,
				"dateModified":  guide.PublishedISO,
				"author":        map[string]any{"@type": "Organization", "name": "DealBurrito Editorial"},
				"publisher": map[string]any{
					"@type": "Organization",
					"name":  "DealBurrito",
					"logo":  map[string]any{"@type": "ImageObject", "url": SiteBaseURL + "/assets/dealburrito-horizontal-tagline.png"},
				},
				"mainEntityOfPage": canonical,
			},
			map[string]any{
				"@type": "BreadcrumbList",
				"itemListElement": []any{
					map[string]any{"@type": "ListItem", "position": 1, "name": "Home", "item": SiteBaseURL + "/"},
					map[string]any{"@type": "ListItem", "position": 2, "name": "Buying Guides", "item": SiteBaseURL + "/guides"},
					map[string]any{"@type": "ListItem", "position": 3, "name": guide.Title, "item": canonical},
				},
			},
		},
	}

	data := struct {
		Catalog    *Catalog
		Guide      Guide
		Picks      []Deal
		MoreGuides []Guide
		User       *User
		SiteBase   string
		Canonical  string
		JSONLD     any
	}{
		Catalog:    cat,
		Guide:      guide,
		Picks:      picks,
		MoreGuides: moreGuides,
		User:       user,
		SiteBase:   SiteBaseURL,
		Canonical:  canonical,
		JSONLD:     jsonLD,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "guide.html", data); err != nil {
		log.Printf("render guide: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleInfoPage(slug string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, ok := a.infoPages[slug]
		if !ok {
			http.NotFound(w, r)
			return
		}
		user, _ := a.userFollows(r)
		data := struct {
			Catalog   *Catalog
			Page      InfoPage
			User      *User
			SiteBase  string
			Canonical string
		}{
			Catalog:   a.getCatalog(),
			Page:      page,
			User:      user,
			SiteBase:  SiteBaseURL,
			Canonical: SiteBaseURL + "/" + page.Slug,
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := a.tmpl.ExecuteTemplate(w, "page.html", data); err != nil {
			log.Printf("render page %s: %v", slug, err)
			http.Error(w, "render error", http.StatusInternalServerError)
		}
	}
}

func (a *App) handleFollowing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	user := currentUser(r)
	if user == nil {
		http.Redirect(w, r, "/login?next=/following", http.StatusSeeOther)
		return
	}
	follows, err := a.store.GetFollows(user.ID)
	if err != nil {
		http.Error(w, "database error", http.StatusInternalServerError)
		return
	}

	brandSet := make(map[string]bool, len(follows.Brands))
	for _, b := range follows.Brands {
		brandSet[strings.ToLower(b)] = true
	}
	catSet := make(map[string]bool, len(follows.Categories))
	for _, c := range follows.Categories {
		catSet[c] = true
	}
	dealSet := make(map[string]bool, len(follows.Deals))
	for _, d := range follows.Deals {
		dealSet[d] = true
	}

	cat := a.getCatalog()
	var matched []Deal
	for _, d := range cat.Deals {
		if dealSet[d.ASIN] || brandSet[strings.ToLower(d.Brand)] || catSet[d.Dept] {
			matched = append(matched, d)
		}
	}

	data := struct {
		Catalog *Catalog
		User    *User
		Follows FollowSet
		Matched []Deal
	}{
		Catalog: cat,
		User:    user,
		Follows: follows,
		Matched: matched,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "following.html", data); err != nil {
		log.Printf("render following: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleAuthPage(mode string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		if currentUser(r) != nil {
			http.Redirect(w, r, "/following", http.StatusSeeOther)
			return
		}
		data := struct {
			Mode  string
			Next  string
			Error string
		}{
			Mode: mode,
			Next: sanitizeNext(r.URL.Query().Get("next")),
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = a.tmpl.ExecuteTemplate(w, "auth.html", data)
	}
}

func sanitizeNext(next string) string {
	if strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") {
		return next
	}
	return "/"
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var login, password, next string
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Login    string `json:"login"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}
		login, password = body.Login, body.Password
	} else {
		login = r.FormValue("login")
		password = r.FormValue("password")
		next = sanitizeNext(r.FormValue("next"))
	}

	user, err := a.store.Authenticate(login, password)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid username/email or password."})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_ = a.tmpl.ExecuteTemplate(w, "auth.html", struct {
			Mode, Next, Error string
		}{Mode: "login", Next: next, Error: "Invalid username/email or password."})
		return
	}

	token, exp, err := a.store.CreateSession(user.ID)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create session"})
			return
		}
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	a.setSessionCookie(w, r, token, exp)

	if wantsJSON(r) {
		follows, _ := a.store.GetFollows(user.ID)
		writeJSON(w, http.StatusOK, map[string]any{"user": user, "follows": follows})
		return
	}
	if next == "" {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *App) handleSignup(w http.ResponseWriter, r *http.Request) {
	var username, email, password, next string
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body struct {
			Username string `json:"username"`
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}
		username, email, password = body.Username, body.Email, body.Password
	} else {
		username = r.FormValue("username")
		email = r.FormValue("email")
		password = r.FormValue("password")
		next = sanitizeNext(r.FormValue("next"))
	}

	user, err := a.store.CreateUser(username, email, password)
	if err != nil {
		msg := "Could not create account."
		if errors.Is(err, ErrUserExists) {
			msg = "That username or email is already registered."
		} else if errors.Is(err, ErrInvalidInput) {
			msg = strings.TrimPrefix(err.Error(), ErrInvalidInput.Error()+": ")
		}
		if wantsJSON(r) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_ = a.tmpl.ExecuteTemplate(w, "auth.html", struct {
			Mode, Next, Error string
		}{Mode: "signup", Next: next, Error: msg})
		return
	}

	token, exp, err := a.store.CreateSession(user.ID)
	if err != nil {
		if wantsJSON(r) {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create session"})
			return
		}
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	a.setSessionCookie(w, r, token, exp)

	if wantsJSON(r) {
		follows, _ := a.store.GetFollows(user.ID)
		writeJSON(w, http.StatusCreated, map[string]any{"user": user, "follows": follows})
		return
	}
	if next == "" {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = a.store.DeleteSession(c.Value)
	}
	a.clearSessionCookie(w, r)
	if wantsJSON(r) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	if user == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil})
		return
	}
	follows, err := a.store.GetFollows(user.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "database error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "follows": follows})
}

func (a *App) handleFollow(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	if user == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "sign in required"})
		return
	}
	var body struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	following, err := a.store.ToggleFollow(user.ID, body.Kind, body.Target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	follows, _ := a.store.GetFollows(user.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"following": following,
		"follows":   follows,
	})
}

func categoryTint(dept string) string {
	switch dept {
	case "kitchen":
		return "#fef3c7"
	case "smarthome":
		return "#dbeafe"
	case "tv":
		return "#ede9fe"
	case "computers":
		return "#e0f2fe"
	case "home":
		return "#dcfce7"
	case "tools":
		return "#ffedd5"
	case "kids":
		return "#fce7f3"
	case "mobile":
		return "#e0e7ff"
	case "games":
		return "#f3e8ff"
	case "cozy":
		return "#fae8ff"
	case "fashion":
		return "#f1f5f9"
	case "travel":
		return "#ccfbf1"
	case "creator":
		return "#fee2e2"
	case "dashcam":
		return "#e2e8f0"
	case "beauty":
		return "#ffe4e6"
	case "fitness":
		return "#d1fae5"
	case "pets":
		return "#fef9c3"
	default:
		return "#f3efe6"
	}
}

func categoryIconSVG(dept string) string {
	switch dept {
	case "kitchen":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M17 8h1a4 4 0 1 1 0 8h-1"/><path d="M3 8h14v9a4 4 0 0 1-4 4H7a4 4 0 0 1-4-4Z"/><line x1="6" y1="2" x2="6" y2="4"/><line x1="10" y1="2" x2="10" y2="4"/><line x1="14" y1="2" x2="14" y2="4"/></svg>`
	case "smarthome":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12.55a11 11 0 0 1 14.08 0"/><path d="M1.42 9a16 16 0 0 1 21.16 0"/><path d="M8.53 16.11a6 6 0 0 1 6.95 0"/><line x1="12" y1="20" x2="12.01" y2="20"/></svg>`
	case "tv":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 18v-6a9 9 0 0 1 18 0v6"/><path d="M21 19a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3Z"/><path d="M3 19a2 2 0 0 0 2 2h1a2 2 0 0 0 2-2v-3a2 2 0 0 0-2-2H3Z"/></svg>`
	case "computers":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="2" y="3" width="20" height="14" rx="2"/><line x1="8" y1="21" x2="16" y2="21"/><line x1="12" y1="17" x2="12" y2="21"/></svg>`
	case "home":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m3 9 9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><polyline points="9 22 9 12 15 12 15 22"/></svg>`
	case "tools":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z"/></svg>`
	case "kids":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="12 2 15.09 8.26 22 9.27 17 14.14 18.18 21.02 12 17.77 5.82 21.02 7 14.14 2 9.27 8.91 8.26 12 2"/></svg>`
	case "mobile":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="5" y="2" width="14" height="20" rx="2" ry="2"/><line x1="12" y1="18" x2="12.01" y2="18"/></svg>`
	case "games":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="6" y1="12" x2="10" y2="12"/><line x1="8" y1="10" x2="8" y2="14"/><line x1="15" y1="13" x2="15.01" y2="13"/><line x1="18" y1="11" x2="18.01" y2="11"/><rect x="2" y="6" width="20" height="12" rx="2"/></svg>`
	case "cozy":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.84 4.61a5.5 5.5 0 0 0-7.78 0L12 5.67l-1.06-1.06a5.5 5.5 0 0 0-7.78 7.78l1.06 1.06L12 21.23l7.78-7.78 1.06-1.06a5.5 5.5 0 0 0 0-7.78z"/></svg>`
	case "fashion":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.38 3.46 16 2a4 4 0 0 1-8 0L3.62 3.46a2 2 0 0 0-1.34 2.23l.58 3.47a1 1 0 0 0 .99.84H6v10c0 1.1.9 2 2 2h8a2 2 0 0 0 2-2V10h2.15a1 1 0 0 0 .99-.84l.58-3.47a2 2 0 0 0-1.34-2.23z"/></svg>`
	case "travel":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="6" y="6" width="12" height="14" rx="2"/><path d="M9 6V4a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v2"/><line x1="9" y1="20" x2="9" y2="22"/><line x1="15" y1="20" x2="15" y2="22"/></svg>`
	case "creator":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3Z"/><path d="M19 10v2a7 7 0 0 1-14 0v-2"/><line x1="12" y1="19" x2="12" y2="22"/></svg>`
	case "dashcam":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M23 19a2 2 0 0 1-2 2H3a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h4l2-3h6l2 3h4a2 2 0 0 1 2 2z"/><circle cx="12" cy="13" r="4"/></svg>`
	case "beauty":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m12 3-1.912 5.813a2 2 0 0 1-1.275 1.275L3 12l5.813 1.912a2 2 0 0 1 1.275 1.275L12 21l1.912-5.813a2 2 0 0 1 1.275-1.275L21 12l-5.813-1.912a2 2 0 0 1-1.275-1.275L12 3Z"/></svg>`
	case "fitness":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6.5 6.5 11 11"/><path d="m21 21-1-1"/><path d="m3 3 1 1"/><path d="m18 22 4-4"/><path d="m2 6 4-4"/><path d="m3 10 7-7"/><path d="m14 21 7-7"/></svg>`
	case "pets":
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="11" cy="4" r="2"/><circle cx="18" cy="8" r="2"/><circle cx="20" cy="16" r="2"/><path d="M9 10a5 5 0 0 1 5 5v3.5a3.5 3.5 0 0 1-6.84 1.045Q6.52 17.48 4.46 16.84A3.5 3.5 0 0 1 5.5 10Z"/></svg>`
	default:
		return `<svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z"/><line x1="7" y1="7" x2="7.01" y2="7"/></svg>`
	}
}
