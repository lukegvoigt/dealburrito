package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const DefaultAffiliateTag = "southgageek-20"
const SiteBaseURL = "https://dealburrito.com"

// MaxLiveOfferAge enforces Amazon Associates IP License Section 2(h):
// Product Advertising Content (prices/images from Creators API) must never be
// cached longer than 24 hours. We expire at 23 hours for safety margin.
const MaxLiveOfferAge = 23 * time.Hour

var validASINRe = regexp.MustCompile(`^[A-Z0-9]{10}$`)

func AffiliateTag() string {
	if tag := strings.TrimSpace(os.Getenv("AMAZON_ASSOCIATE_TAG")); tag != "" {
		return tag
	}
	return DefaultAffiliateTag
}

type RawDataset struct {
	Depts []RawDept `json:"depts"`
	Deals []RawDeal `json:"deals"`
}

type RawDept struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Desc string `json:"desc"`
}

type RawDeal struct {
	ASIN      string   `json:"a"`
	Brand     string   `json:"b"`
	Dept      string   `json:"d"`
	Name      string   `json:"n"`
	Note      string   `json:"o"`
	Tags      []string `json:"tags,omitempty"`
	Pick      bool     `json:"pick,omitempty"`
	Gift      bool     `json:"gift,omitempty"`
	Essential bool     `json:"essential,omitempty"`
}

type Dept struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Desc  string `json:"desc"`
	Count int    `json:"count"`
}

// LiveOffer holds optional, short-lived (<24h) data fetched exclusively via
// Amazon's official Creators API once the account is approved and eligible.
type LiveOffer struct {
	Price      string    `json:"price,omitempty"`
	SavingsPct int       `json:"savingsPct,omitempty"`
	ImageURL   string    `json:"imageUrl,omitempty"`
	FetchedAt  time.Time `json:"fetchedAt,omitempty"`
}

type Deal struct {
	ASIN      string   `json:"a"`
	Brand     string   `json:"b"`
	Dept      string   `json:"d"`
	DeptName  string   `json:"dn"`
	Name      string   `json:"n"`
	Note      string   `json:"o"`
	Tags      []string `json:"tags,omitempty"`
	URL       string   `json:"u"`
	Pick      bool     `json:"pick,omitempty"`
	Gift      bool     `json:"gift,omitempty"`
	Essential bool     `json:"essential,omitempty"`

	// Populated ONLY when Amazon Creators API is actively configured and fresh (<24h).
	APIImage   string `json:"apiImage,omitempty"`
	APIPrice   string `json:"apiPrice,omitempty"`
	APISavings int    `json:"apiSavings,omitempty"`
	PriceAsOf  string `json:"priceAsOf,omitempty"`
}

type Catalog struct {
	Deals           []Deal            `json:"deals"`
	Depts           []Dept            `json:"depts"`
	DeptMap         map[string]string `json:"deptMap"`
	DeptByKey       map[string]Dept   `json:"-"`
	DealByASIN      map[string]Deal   `json:"-"`
	TotalDeals      int               `json:"totalDeals"`
	TotalBrand      int               `json:"totalBrands"`
	EditorPickCount int               `json:"editorPickCount"`
	GiftCount       int               `json:"giftCount"`
	EssentialCount  int               `json:"essentialCount"`
	HasAPIOffers    bool              `json:"hasApiOffers"`
	LastUpdated     string            `json:"lastUpdated"`
}

func affiliateURL(asin string) string {
	return fmt.Sprintf("https://www.amazon.com/dp/%s?tag=%s", asin, AffiliateTag())
}

func LoadCatalog(rawJSON []byte) (*Catalog, error) {
	rawJSON = []byte(strings.TrimPrefix(string(rawJSON), "\uFEFF"))

	var raw RawDataset
	if err := json.Unmarshal(rawJSON, &raw); err != nil {
		return nil, fmt.Errorf("parse deals.json: %w", err)
	}

	deptMap := make(map[string]string, len(raw.Depts))
	deptInfo := make(map[string]RawDept, len(raw.Depts))
	for _, d := range raw.Depts {
		k := strings.TrimSpace(d.Key)
		if k == "" {
			continue
		}
		deptMap[k] = strings.TrimSpace(d.Name)
		deptInfo[k] = d
	}

	seenASIN := make(map[string]struct{}, len(raw.Deals))
	deals := make([]Deal, 0, len(raw.Deals))
	dealByASIN := make(map[string]Deal, len(raw.Deals))
	brandSet := make(map[string]struct{})
	deptCounts := make(map[string]int)
	pickCount := 0
	giftCount := 0
	essentialCount := 0

	for _, d := range raw.Deals {
		asin := strings.ToUpper(strings.TrimSpace(d.ASIN))
		if !validASINRe.MatchString(asin) {
			continue
		}
		if _, dup := seenASIN[asin]; dup {
			continue
		}
		deptKey := strings.TrimSpace(d.Dept)
		deptName, ok := deptMap[deptKey]
		if !ok {
			continue
		}
		seenASIN[asin] = struct{}{}

		deal := Deal{
			ASIN:      asin,
			Brand:     strings.TrimSpace(d.Brand),
			Dept:      deptKey,
			DeptName:  deptName,
			Name:      strings.TrimSpace(d.Name),
			Note:      strings.TrimSpace(d.Note),
			Tags:      d.Tags,
			URL:       affiliateURL(asin),
			Pick:      d.Pick,
			Gift:      d.Gift,
			Essential: d.Essential,
		}
		deals = append(deals, deal)
		dealByASIN[asin] = deal
		brandSet[strings.ToLower(deal.Brand)] = struct{}{}
		deptCounts[deptKey]++
		if deal.Pick {
			pickCount++
		}
		if deal.Gift {
			giftCount++
		}
		if deal.Essential {
			essentialCount++
		}
	}

	// Default ordering: Editor's Picks first, then alphabetical by product name.
	sort.Slice(deals, func(i, j int) bool {
		if deals[i].Pick != deals[j].Pick {
			return deals[i].Pick
		}
		return deals[i].Name < deals[j].Name
	})

	depts := make([]Dept, 0, len(raw.Depts))
	deptByKey := make(map[string]Dept, len(raw.Depts))
	for _, rd := range raw.Depts {
		c := deptCounts[rd.Key]
		if c == 0 {
			continue
		}
		dep := Dept{
			Key:   rd.Key,
			Name:  rd.Name,
			Desc:  rd.Desc,
			Count: c,
		}
		depts = append(depts, dep)
		deptByKey[rd.Key] = dep
	}

	return &Catalog{
		Deals:           deals,
		Depts:           depts,
		DeptMap:         deptMap,
		DeptByKey:       deptByKey,
		DealByASIN:      dealByASIN,
		TotalDeals:      len(deals),
		TotalBrand:      len(brandSet),
		EditorPickCount: pickCount,
		GiftCount:       giftCount,
		EssentialCount:  essentialCount,
		HasAPIOffers:    false,
		LastUpdated:     "December 2026",
	}, nil
}

// ApplyLiveOffers merges fresh (<24h) Creators API offer data onto the base catalog.
// Any entry older than MaxLiveOfferAge is automatically ignored to remain strictly
// compliant with Amazon's IP License Section 2(h) and 2(i).
func ApplyLiveOffers(base *Catalog, offers map[string]LiveOffer, now time.Time) *Catalog {
	if len(offers) == 0 {
		return base
	}
	clone := *base
	clone.Deals = make([]Deal, len(base.Deals))
	clone.DealByASIN = make(map[string]Deal, len(base.Deals))
	hasAny := false

	for i, d := range base.Deals {
		if off, ok := offers[d.ASIN]; ok && !off.FetchedAt.IsZero() && now.Sub(off.FetchedAt) <= MaxLiveOfferAge {
			d.APIImage = off.ImageURL
			d.APIPrice = off.Price
			d.APISavings = off.SavingsPct
			d.PriceAsOf = off.FetchedAt.UTC().Format("01/02/2006 15:04 UTC")
			hasAny = true
		}
		clone.Deals[i] = d
		clone.DealByASIN[d.ASIN] = d
	}
	clone.HasAPIOffers = hasAny
	return &clone
}

func (c *Catalog) DealsInDept(deptKey string) []Deal {
	var out []Deal
	for _, d := range c.Deals {
		if d.Dept == deptKey {
			out = append(out, d)
		}
	}
	return out
}

func (c *Catalog) DealsByASINs(asins []string) []Deal {
	out := make([]Deal, 0, len(asins))
	for _, a := range asins {
		if d, ok := c.DealByASIN[strings.ToUpper(strings.TrimSpace(a))]; ok {
			out = append(out, d)
		}
	}
	return out
}
