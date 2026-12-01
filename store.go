package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrUserExists   = errors.New("username or email already taken")
	ErrBadCreds     = errors.New("invalid username/email or password")
	ErrInvalidInput = errors.New("invalid input")
)

var usernameRe = regexp.MustCompile(`^[a-zA-Z0-9_]{3,24}$`)

var (
	bktUsersByID    = []byte("users_by_id")
	bktUserByName   = []byte("user_by_name")
	bktUserByEmail  = []byte("user_by_email")
	bktSessions     = []byte("sessions")
	bktFollows      = []byte("follows")
)

type User struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

type userRecord struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"passwordHash"`
	CreatedAt    time.Time `json:"createdAt"`
}

type sessionRecord struct {
	UserID    int64     `json:"userId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type FollowSet struct {
	Brands     []string `json:"brands"`
	Categories []string `json:"categories"`
	Deals      []string `json:"deals"`
}

type Store struct {
	db *bolt.DB
}

func OpenStore(dbPath string) (*Store, error) {
	db, err := bolt.Open(dbPath, 0600, &bolt.Options{Timeout: 3 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open bbolt: %w", err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bktUsersByID, bktUserByName, bktUserByEmail, bktSessions, bktFollows} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("init buckets: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func itob(v int64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(v))
	return b
}

func btoi(b []byte) int64 {
	if len(b) != 8 {
		return 0
	}
	return int64(binary.BigEndian.Uint64(b))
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

	nameKey := []byte(strings.ToLower(username))
	emailKey := []byte(email)
	now := time.Now().UTC()
	var created User

	err = s.db.Update(func(tx *bolt.Tx) error {
		byName := tx.Bucket(bktUserByName)
		byEmail := tx.Bucket(bktUserByEmail)
		byID := tx.Bucket(bktUsersByID)

		if byName.Get(nameKey) != nil || byEmail.Get(emailKey) != nil {
			return ErrUserExists
		}

		seq, err := byID.NextSequence()
		if err != nil {
			return err
		}
		id := int64(seq)
		rec := userRecord{
			ID:           id,
			Username:     username,
			Email:        email,
			PasswordHash: string(hash),
			CreatedAt:    now,
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		idBytes := itob(id)
		if err := byID.Put(idBytes, raw); err != nil {
			return err
		}
		if err := byName.Put(nameKey, idBytes); err != nil {
			return err
		}
		if err := byEmail.Put(emailKey, idBytes); err != nil {
			return err
		}
		created = User{ID: id, Username: username, Email: email, CreatedAt: now}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &created, nil
}

func (s *Store) Authenticate(login, password string) (*User, error) {
	login = strings.TrimSpace(login)
	if login == "" || password == "" {
		return nil, ErrBadCreds
	}

	var rec userRecord
	err := s.db.View(func(tx *bolt.Tx) error {
		key := []byte(strings.ToLower(login))
		idBytes := tx.Bucket(bktUserByName).Get(key)
		if idBytes == nil {
			idBytes = tx.Bucket(bktUserByEmail).Get(key)
		}
		if idBytes == nil {
			return ErrBadCreds
		}
		raw := tx.Bucket(bktUsersByID).Get(idBytes)
		if raw == nil {
			return ErrBadCreds
		}
		return json.Unmarshal(raw, &rec)
	})
	if err != nil {
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(rec.PasswordHash), []byte(password)); err != nil {
		return nil, ErrBadCreds
	}
	return &User{ID: rec.ID, Username: rec.Username, Email: rec.Email, CreatedAt: rec.CreatedAt}, nil
}

func (s *Store) CreateSession(userID int64) (string, time.Time, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(buf)
	exp := time.Now().UTC().Add(30 * 24 * time.Hour)

	raw, err := json.Marshal(sessionRecord{UserID: userID, ExpiresAt: exp})
	if err != nil {
		return "", time.Time{}, err
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bktSessions).Put([]byte(token), raw)
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return token, exp, nil
}

func (s *Store) GetUserBySession(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	var sess sessionRecord
	var rec userRecord
	expired := false

	err := s.db.View(func(tx *bolt.Tx) error {
		raw := tx.Bucket(bktSessions).Get([]byte(token))
		if raw == nil {
			return nil
		}
		if err := json.Unmarshal(raw, &sess); err != nil {
			return err
		}
		if time.Now().UTC().After(sess.ExpiresAt) {
			expired = true
			return nil
		}
		uraw := tx.Bucket(bktUsersByID).Get(itob(sess.UserID))
		if uraw == nil {
			return nil
		}
		return json.Unmarshal(uraw, &rec)
	})
	if err != nil {
		return nil, err
	}
	if expired {
		_ = s.DeleteSession(token)
		return nil, nil
	}
	if rec.ID == 0 {
		return nil, nil
	}
	return &User{ID: rec.ID, Username: rec.Username, Email: rec.Email, CreatedAt: rec.CreatedAt}, nil
}

func (s *Store) DeleteSession(token string) error {
	if token == "" {
		return nil
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bktSessions).Delete([]byte(token))
	})
}

func (s *Store) ToggleFollow(userID int64, kind, target string) (following bool, err error) {
	target = strings.TrimSpace(target)
	if target == "" || (kind != "brand" && kind != "category" && kind != "deal") {
		return false, ErrInvalidInput
	}

	err = s.db.Update(func(tx *bolt.Tx) error {
		root := tx.Bucket(bktFollows)
		ub, err := root.CreateBucketIfNotExists(itob(userID))
		if err != nil {
			return err
		}
		kb, err := ub.CreateBucketIfNotExists([]byte(kind))
		if err != nil {
			return err
		}
		tkey := []byte(target)
		if kb.Get(tkey) != nil {
			following = false
			return kb.Delete(tkey)
		}
		following = true
		return kb.Put(tkey, []byte("1"))
	})
	return following, err
}

func (s *Store) GetFollows(userID int64) (FollowSet, error) {
	fs := FollowSet{
		Brands:     []string{},
		Categories: []string{},
		Deals:      []string{},
	}
	err := s.db.View(func(tx *bolt.Tx) error {
		ub := tx.Bucket(bktFollows).Bucket(itob(userID))
		if ub == nil {
			return nil
		}
		readKind := func(kind string, dest *[]string) {
			kb := ub.Bucket([]byte(kind))
			if kb == nil {
				return
			}
			_ = kb.ForEach(func(k, _ []byte) error {
				*dest = append(*dest, string(k))
				return nil
			})
		}
		readKind("brand", &fs.Brands)
		readKind("category", &fs.Categories)
		readKind("deal", &fs.Deals)
		return nil
	})
	return fs, err
}
