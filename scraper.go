package main

import (
	"log"
	"os"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// Legacy bucket name from earlier RSS/competitor scraper versions.
// Purged on startup so stale/non-compliant scraped entries never leak into prod.
var bktLegacyScrapedDeals = []byte("scraped_deals")

// CreatorsAPIConfig holds official Amazon Associates Creators API credentials.
// Per Amazon Associates Program Policies, live prices and Amazon product images
// are ONLY displayed when fetched from the official Creators API after account
// approval (and 10+ qualifying referred sales in 30 days).
type CreatorsAPIConfig struct {
	CredentialID     string
	CredentialSecret string
	AssociateTag     string
	Region           string
}

func LoadCreatorsAPIConfig() CreatorsAPIConfig {
	region := strings.TrimSpace(os.Getenv("AMAZON_CREATORS_REGION"))
	if region == "" {
		region = "us-east-1"
	}
	return CreatorsAPIConfig{
		CredentialID:     strings.TrimSpace(os.Getenv("AMAZON_CREATORS_CREDENTIAL_ID")),
		CredentialSecret: strings.TrimSpace(os.Getenv("AMAZON_CREATORS_CREDENTIAL_SECRET")),
		AssociateTag:     AffiliateTag(),
		Region:           region,
	}
}

func (c CreatorsAPIConfig) Enabled() bool {
	return c.CredentialID != "" && c.CredentialSecret != ""
}

type CatalogStatus struct {
	Mode               string    `json:"mode"`
	CreatorsAPIEnabled bool      `json:"creatorsApiEnabled"`
	AssociateTag       string    `json:"associateTag"`
	ActiveProducts     int       `json:"activeProducts"`
	Categories         int       `json:"categories"`
	Guides             int       `json:"guides"`
	CheckedAt          time.Time `json:"checkedAt"`
}

// ClearLegacyScrapedDeals deletes the legacy scraped_deals bucket from bbolt
// without touching user accounts, sessions, or user follows.
func (s *Store) ClearLegacyScrapedDeals() (int, error) {
	removed := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bktLegacyScrapedDeals)
		if b == nil {
			return nil
		}
		removed = b.Stats().KeyN
		return tx.DeleteBucket(bktLegacyScrapedDeals)
	})
	if err != nil {
		return 0, err
	}
	if removed > 0 {
		log.Printf("compliance cleanup: purged %d legacy scraped deal records", removed)
	}
	return removed, nil
}
