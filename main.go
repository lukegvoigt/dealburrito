package main

import (
	"context"
	"embed"
	"encoding/json"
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
	lastScrape  ScrapeStats
	store       *Store
	tmpl        *template.Template
}

func (a *App) getCatalog() *Catalog {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.catalog
}

func (a *App) RefreshCatalog() {
	scraped, err := a.store.LoadScrapedDeals()
	if err != nil {
		log.Printf("load scraped deals: %v", err)
		return
	}
	merged := MergeCatalog(a.baseCatalog, scraped)
	a.mu.Lock()
	a.catalog = merged
	a.mu.Unlock()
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
	if err := store.InitScraperBucket(); err != nil {
		log.Fatalf("init scraper bucket: %v", err)
	}

	funcMap := template.FuncMap{
		"json": func(v any) (template.JS, error) {
			b, err := json.Marshal(v)
			if err != nil {
				return "", err
			}
			// Prevent </script> injection inside <script> tags.
			s := strings.ReplaceAll(string(b), "<", `\u003c`)
			return template.JS(s), nil
		},
	}

	tmpl, err := template.New("").Funcs(funcMap).ParseFS(embeddedFS, "templates/*.html")
	if err != nil {
		log.Fatalf("parse templates: %v", err)
	}

	app := &App{
		baseCatalog: catalog,
		catalog:     catalog,
		store:       store,
		tmpl:        tmpl,
	}
	app.RefreshCatalog()

	scrapeCtx, scrapeCancel := context.WithCancel(context.Background())
	defer scrapeCancel()
	StartScraperLoop(scrapeCtx, app, 15*time.Minute)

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
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		app.mu.RLock()
		st := app.lastScrape
		app.mu.RUnlock()
		writeJSON(w, http.StatusOK, st)
	})
	mux.HandleFunc("GET /", app.handleHome)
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
		log.Printf("DealBurrito listening on http://localhost:%s (%d deals)", port, catalog.TotalDeals)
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

func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	user := currentUser(r)
	follows := FollowSet{Brands: []string{}, Categories: []string{}, Deals: []string{}}
	if user != nil {
		if f, err := a.store.GetFollows(user.ID); err == nil {
			follows = f
		}
	}

	data := struct {
		Catalog *Catalog
		User    *User
		Follows FollowSet
	}{
		Catalog: a.getCatalog(),
		User:    user,
		Follows: follows,
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
		log.Printf("render index: %v", err)
		http.Error(w, "render error", http.StatusInternalServerError)
	}
}

func (a *App) handleFollowing(w http.ResponseWriter, r *http.Request) {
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
		brandSet[b] = true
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
		if dealSet[d.ASIN] || brandSet[d.Brand] || catSet[d.Dept] {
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
