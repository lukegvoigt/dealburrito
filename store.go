package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var (
	ErrUserExists  = errors.New("username or email already taken")
	ErrBadCreds    = errors.New("invalid username/email or password")
	ErrInvalidInput = errors.New("invalid input")
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_]{3,24}$`)

type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

type FollowSet struct {
	Brands     []string `json:"brands"`
	Categories []string `json:"categories"`
	Deals      []string `json:"deals"`
}

type Store struct {
	db *sql.DB
}

func OpenStore(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	stmts := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA foreign_keys=ON;`,
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL UNIQUE COLLATE NOCASE,
			email TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS sessions (
			token TEXT PRIMARY KEY,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			expires_at DATETIME NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);`,
		`CREATE TABLE IF NOT EXISTS follows (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			kind TEXT NOT NULL CHECK(kind IN ('brand', 'category', 'deal')),
			target TEXT NOT NULL,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (user_id, kind, target)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_follows_user ON follows(user_id);`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			db.Close()
			return nil, fmt.Errorf("init db: %w", err)
		}
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) CreateUser(username, email, password string) (*User, error) {
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(strings.ToLower(email))

	if !usernameRe.MatchString(username) {
		return nil, fmt.Errorf("%w: username must be 3-24 letters, numbers, or underscores", ErrInvalidInput)
	}
	if !strings.Contains(email, "@") || len(email) < 5 || len(email) > 120 {
		return nil, fmt.Errorf("%w: please enter a valid email address", ErrInvalidInput)
	}
	if len(password) < 6 || len(password) > 128 {
		return nil, fmt.Errorf("%w: password must be at least 6 characters", ErrInvalidInput)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	res, err := s.db.Exec(
		`INSERT INTO users (username, email, password_hash) VALUES (?, ?, ?)`,
		username, email, string(hash),
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrUserExists
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, Username: username, Email: email, CreatedAt: time.Now().UTC()}, nil
}

func (s *Store) Authenticate(login, password string) (*User, error) {
	login = strings.TrimSpace(login)
	if login == "" || password == "" {
		return nil, ErrBadCreds
	}

	var u User
	var hash string
	err := s.db.QueryRow(
		`SELECT id, username, email, password_hash, created_at FROM users WHERE username = ? OR email = ? LIMIT 1`,
		login, strings.ToLower(login),
	).Scan(&u.ID, &u.Username, &u.Email, &hash, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrBadCreds
	}
	if err != nil {
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		return nil, ErrBadCreds
	}
	return &u, nil
}

func (s *Store) CreateSession(userID int64) (string, time.Time, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(buf)
	exp := time.Now().UTC().Add(30 * 24 * time.Hour)
	if _, err := s.db.Exec(`INSERT INTO sessions (token, user_id, expires_at) VALUES (?, ?, ?)`, token, userID, exp); err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

func (s *Store) GetUserBySession(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	var u User
	var exp time.Time
	err := s.db.QueryRow(`
		SELECT u.id, u.username, u.email, u.created_at, s.expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token = ?
	`, token).Scan(&u.ID, &u.Username, &u.Email, &u.CreatedAt, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().After(exp) {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
		return nil, nil
	}
	return &u, nil
}

func (s *Store) DeleteSession(token string) error {
	if token == "" {
		return nil
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *Store) ToggleFollow(userID int64, kind, target string) (following bool, err error) {
	target = strings.TrimSpace(target)
	if target == "" || (kind != "brand" && kind != "category" && kind != "deal") {
		return false, ErrInvalidInput
	}

	var exists int
	err = s.db.QueryRow(
		`SELECT 1 FROM follows WHERE user_id = ? AND kind = ? AND target = ?`,
		userID, kind, target,
	).Scan(&exists)
	if err == nil {
		_, err = s.db.Exec(
			`DELETE FROM follows WHERE user_id = ? AND kind = ? AND target = ?`,
			userID, kind, target,
		)
		return false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	_, err = s.db.Exec(
		`INSERT INTO follows (user_id, kind, target) VALUES (?, ?, ?)`,
		userID, kind, target,
	)
	return true, err
}

func (s *Store) GetFollows(userID int64) (FollowSet, error) {
	fs := FollowSet{
		Brands:     []string{},
		Categories: []string{},
		Deals:      []string{},
	}
	rows, err := s.db.Query(`SELECT kind, target FROM follows WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return fs, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, target string
		if err := rows.Scan(&kind, &target); err != nil {
			return fs, err
		}
		switch kind {
		case "brand":
			fs.Brands = append(fs.Brands, target)
		case "category":
			fs.Categories = append(fs.Categories, target)
		case "deal":
			fs.Deals = append(fs.Deals, target)
		}
	}
	return fs, rows.Err()
}
