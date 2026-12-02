package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

var bktScrapedDeals = []byte("scraped_deals")

type ScrapedDeal struct {
	ID         string     `json:"id"`
	Name       string     `json:"n"`
	Note       string     `json:"o"`
	Dept       string     `json:"d"`
	ASIN       string     `json:"a"`
	Discount   int        `json:"p"`
	Price      string     `json:"price,omitempty"`
	Store      string     `json:"store"`
	Source     string     `json:"source"`
	Image      string     `json:"i"`
	Brand      string     `json:"b"`
	URL        string     `json:"u"`
	ScrapedAt  time.Time  `json:"scrapedAt"`
	LastSeen   time.Time  `json:"lastSeen"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	MissedRuns int        `json:"missedRuns,omitempty"`
}

type ScrapeStats struct {
	LastRunAt   time.Time      `json:"lastRunAt"`
	Added       int            `json:"added"`
	Updated     int            `json:"updated"`
	Removed     int            `json:"removed"`
	ActiveDeals int            `json:"activeDeals"`
	Sources     map[string]int `json:"sources"`
}

type rssFeed struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title       string   `xml:"title"`
	Link        string   `xml:"link"`
	Description string   `xml:"description"`
	Encoded     string   `xml:"encoded"`
	PubDate     string   `xml:"pubDate"`
	GUID        string   `xml:"guid"`
	Retailer    string   `xml:"retailer"`
	Category    string   `xml:"category"`
	Price       string   `xml:"price"`
	Expires     string   `xml:"expires"`
	Media       rssMedia `xml:"content"`
}

type rssMedia struct {
	URL string `xml:"url,attr"`
}

var (
	reHTMLTag = regexp.MustCompile(`<[^>]*>`)
	reImgSrc  = regexp.MustCompile(`src=["']([^"']+)["']`)
	rePctOff  = regexp.MustCompile(`(?i)(\d{1,2})\s*%\s*off`)
	rePrice   = regexp.MustCompile(`\$([0-9,]+(?:\.[0-9]{2})?)`)
	reASIN    = regexp.MustCompile(`/(?:dp|gp/product)/(B0[A-Z0-9]{8})`)
	reSpace   = regexp.MustCompile(`\s+`)
)

var knownBrands = []string{
	"Apple", "Samsung", "Sony", "LG", "Anker", "UGREEN", "LEGO", "Nike", "adidas",
	"Dell", "Lenovo", "HP", "ASUS", "MSI", "Acer", "Logitech", "Razer", "Bose",
	"Beats", "JBL", "Sonos", "KitchenAid", "Ninja", "Shark", "Dyson", "DEWALT",
	"Milwaukee", "Ryobi", "Craftsman", "Makita", "Blink", "Ring", "Arlo", "eufy",
	"TP-Link", "Netgear", "Google", "Amazon", "Kindle", "Fire", "PlayStation",
	"Xbox", "Nintendo", "Columbia", "Carhartt", "Levi's", "Skechers", "Crocs",
	"VEVOR", "Ecoflow", "Jackery", "Stanley", "YETI", "Govee", "Philips",
}

var knownStores = []string{
	"Amazon", "Best Buy", "Walmart", "Target", "Home Depot", "Lowe's", "eBay",
	"Nike", "AliExpress", "Adorama", "Woot!", "Lenovo", "Macy's", "Costco",
	"Sam's Club", "Newegg", "B&H", "REI", "Kohls", "Kohl's", "Harbor Freight",
	"Tractor Supply", "Samsung", "Dell", "HP", "Vevor", "Under Armour",
}

func (s *Store) InitScraperBucket() error {
	return s.db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(bktScrapedDeals)
		return err
	})
}

// SyncScrapedDeals upserts deals from sources that succeeded in this run and
// removes expired deals:
//   - Any deal whose ExpiresAt is in the past
//   - Catalog-style sources (SmartValueChoice, Woot) missing from 2+ consecutive successful runs
//   - RSS feed items (Slickdeals, DealNews, Ben's Bargains) not seen for >36 hours
func (s *Store) SyncScrapedDeals(incoming []ScrapedDeal, succeededSources map[string]bool) (added, updated, removed int, err error) {
	now := time.Now().UTC()
	rssMaxAge := 36 * time.Hour

	incomingByID := make(map[string]ScrapedDeal, len(incoming))
	for _, d := range incoming {
		if !isAmazonAffiliateDeal(d) {
			continue
		}
		if d.ExpiresAt != nil && d.ExpiresAt.Before(now) {
			continue
		}
		if d.LastSeen.IsZero() {
			d.LastSeen = now
		}
		if d.ScrapedAt.IsZero() {
			d.ScrapedAt = now
		}
		incomingByID[d.ID] = d
	}

	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bktScrapedDeals)
		if b == nil {
			var berr error
			b, berr = tx.CreateBucketIfNotExists(bktScrapedDeals)
			if berr != nil {
				return berr
			}
		}

		var toDelete [][]byte
		var toUpdate []ScrapedDeal

		_ = b.ForEach(func(k, v []byte) error {
			var existing ScrapedDeal
			if err := json.Unmarshal(v, &existing); err != nil {
				toDelete = append(toDelete, append([]byte(nil), k...))
				return nil
			}
			// 0. Enforce Amazon-only affiliate deals
			if !isAmazonAffiliateDeal(existing) {
				toDelete = append(toDelete, append([]byte(nil), k...))
				return nil
			}
			// 1. Explicit expiration timestamp passed
			if existing.ExpiresAt != nil && existing.ExpiresAt.Before(now) {
				toDelete = append(toDelete, append([]byte(nil), k...))
				return nil
			}
			// 2. Seen in this run -> keep and reset MissedRuns
			if fresh, ok := incomingByID[existing.ID]; ok {
				fresh.ScrapedAt = existing.ScrapedAt
				fresh.LastSeen = now
				fresh.MissedRuns = 0
				toUpdate = append(toUpdate, fresh)
				delete(incomingByID, existing.ID)
				updated++
				return nil
			}
			// 3. Not in this run -> expire based on source type
			isCatalogSource := existing.Source == "SmartValueChoice" || existing.Source == "Woot"
			if isCatalogSource && succeededSources[existing.Source] {
				existing.MissedRuns++
				if existing.MissedRuns >= 2 {
					toDelete = append(toDelete, append([]byte(nil), k...))
					return nil
				}
				toUpdate = append(toUpdate, existing)
				return nil
			}
			last := existing.LastSeen
			if last.IsZero() {
				last = existing.ScrapedAt
			}
			if now.Sub(last) > rssMaxAge {
				toDelete = append(toDelete, append([]byte(nil), k...))
				return nil
			}
			return nil
		})

		for _, k := range toDelete {
			if err := b.Delete(k); err != nil {
				return err
			}
			removed++
		}
		for _, d := range toUpdate {
			raw, merr := json.Marshal(d)
			if merr != nil {
				continue
			}
			if perr := b.Put([]byte(d.ID), raw); perr != nil {
				return perr
			}
		}
		for _, d := range incomingByID {
			raw, merr := json.Marshal(d)
			if merr != nil {
				continue
			}
			if perr := b.Put([]byte(d.ID), raw); perr != nil {
				return perr
			}
			added++
		}
		return nil
	})
	return added, updated, removed, err
}

func (s *Store) LoadScrapedDeals() ([]ScrapedDeal, error) {
	now := time.Now().UTC()
	var out []ScrapedDeal
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bktScrapedDeals)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			var d ScrapedDeal
			if err := json.Unmarshal(v, &d); err == nil {
				if !isAmazonAffiliateDeal(d) {
					return nil
				}
				if d.ExpiresAt != nil && d.ExpiresAt.Before(now) {
					return nil
				}
				out = append(out, d)
			}
			return nil
		})
	})
	return out, err
}

func StartScraperLoop(ctx context.Context, app *App, interval time.Duration) {
	go func() {
		app.RunScrapeOnce(ctx)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				app.RunScrapeOnce(ctx)
			}
		}
	}()
}

func (a *App) RunScrapeOnce(ctx context.Context) {
	client := &http.Client{Timeout: 15 * time.Second}
	var collected []ScrapedDeal
	succeeded := make(map[string]bool)
	sourceCounts := make(map[string]int)

	if sd, err := scrapeSlickdealsRSS(ctx, client); err != nil {
		log.Printf("scraper slickdeals: %v", err)
	} else {
		collected = append(collected, sd...)
		succeeded["Slickdeals"] = true
		sourceCounts["Slickdeals"] = len(sd)
	}

	if dn, err := scrapeDealNewsRSS(ctx, client); err != nil {
		log.Printf("scraper dealnews: %v", err)
	} else {
		collected = append(collected, dn...)
		succeeded["DealNews"] = true
		sourceCounts["DealNews"] = len(dn)
	}

	if bb, err := scrapeBensBargainsRSS(ctx, client); err != nil {
		log.Printf("scraper bensbargains: %v", err)
	} else {
		collected = append(collected, bb...)
		succeeded["Ben's Bargains"] = true
		sourceCounts["Ben's Bargains"] = len(bb)
	}

	if sc, err := scrapeWithScrapling(ctx); err != nil {
		log.Printf("scraper scrapling: %v", err)
	} else if len(sc) > 0 {
		collected = append(collected, sc...)
		for _, d := range sc {
			succeeded[d.Source] = true
			sourceCounts[d.Source]++
		}
	}

	if len(succeeded) == 0 {
		return
	}

	added, updated, removed, err := a.store.SyncScrapedDeals(collected, succeeded)
	if err != nil {
		log.Printf("scraper sync: %v", err)
		return
	}
	a.RefreshCatalog()
	total := a.getCatalog().TotalDeals

	a.mu.Lock()
	a.lastScrape = ScrapeStats{
		LastRunAt:   time.Now().UTC(),
		Added:       added,
		Updated:     updated,
		Removed:     removed,
		ActiveDeals: total,
		Sources:     sourceCounts,
	}
	a.mu.Unlock()

	log.Printf("scraper sync: +%d new, %d refreshed, -%d expired/removed, active=%d", added, updated, removed, total)
}

func scrapeWithScrapling(ctx context.Context) ([]ScrapedDeal, error) {
	py := os.Getenv("SCRAPLING_PYTHON")
	if py == "" {
		py = "/opt/dealburrito/venv/bin/python"
	}
	script := os.Getenv("SCRAPLING_SCRIPT")
	if script == "" {
		script = "/opt/dealburrito/scripts/scrapling_deals.py"
	}
	if _, err := os.Stat(py); err != nil {
		return nil, nil
	}
	if _, err := os.Stat(script); err != nil {
		return nil, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, py, script)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var deals []ScrapedDeal
	if err := json.Unmarshal(out, &deals); err != nil {
		return nil, err
	}
	return deals, nil
}

func fetchBody(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml, */*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func scrapeSlickdealsRSS(ctx context.Context, client *http.Client) ([]ScrapedDeal, error) {
	raw, err := fetchBody(ctx, client, "https://slickdeals.net/newsearch.php?mode=frontpage&searcharea=deals&searchin=first&rss=1")
	if err != nil {
		return nil, err
	}
	var feed rssFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var out []ScrapedDeal
	for _, it := range feed.Channel.Items {
		title := cleanText(it.Title)
		if title == "" {
			continue
		}
		body := it.Encoded + " " + it.Description
		img := extractImg(body)
		plainDesc := cleanText(reHTMLTag.ReplaceAllString(it.Description, " "))
		store := detectStore(title + " " + plainDesc)
		if !strings.EqualFold(store, "Amazon") {
			continue
		}
		pct := extractDiscount(title + " " + plainDesc)
		price := extractFirstPrice(title + " " + plainDesc)
		asin := extractASIN(body)
		destURL := buildDealURL("Amazon", asin, title, "")

		out = append(out, ScrapedDeal{
			ID:        "sd:" + slugID(it.GUID, title),
			Name:      title,
			Note:      trimNote(plainDesc, price, store),
			Dept:      inferDept(title + " " + plainDesc),
			ASIN:      asin,
			Discount:  pct,
			Price:     price,
			Store:     store,
			Source:    "Slickdeals",
			Image:     img,
			Brand:     detectBrand(title, store),
			URL:       destURL,
			ScrapedAt: now,
			LastSeen:  now,
		})
	}
	return out, nil
}

func scrapeDealNewsRSS(ctx context.Context, client *http.Client) ([]ScrapedDeal, error) {
	raw, err := fetchBody(ctx, client, "https://www.dealnews.com/?rss=1")
	if err != nil {
		return nil, err
	}
	var feed rssFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var out []ScrapedDeal
	for _, it := range feed.Channel.Items {
		title := cleanText(it.Title)
		if title == "" {
			continue
		}
		var expiresAt *time.Time
		if it.Expires != "" {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(it.Expires)); err == nil {
				utc := t.UTC()
				if utc.Before(now) {
					continue
				}
				expiresAt = &utc
			}
		}
		img := it.Media.URL
		if img == "" {
			img = extractImg(it.Description)
		}
		plainDesc := cleanText(reHTMLTag.ReplaceAllString(it.Description, " "))
		store := strings.TrimSpace(it.Retailer)
		if store == "" {
			store = detectStore(title + " " + plainDesc)
		}
		if !strings.EqualFold(store, "Amazon") {
			continue
		}
		price := ""
		if it.Price != "" {
			price = "$" + strings.TrimSpace(it.Price)
		} else {
			price = extractFirstPrice(title)
		}
		pct := extractDiscount(title + " " + plainDesc)
		asin := extractASIN(it.Description + " " + it.Link)
		destURL := buildDealURL("Amazon", asin, title, "")

		out = append(out, ScrapedDeal{
			ID:        "dn:" + slugID(it.GUID, title),
			Name:      title,
			Note:      trimNote(plainDesc, price, store),
			Dept:      inferDept(it.Category + " " + title),
			ASIN:      asin,
			Discount:  pct,
			Price:     price,
			Store:     store,
			Source:    "DealNews",
			Image:     img,
			Brand:     detectBrand(title, store),
			URL:       destURL,
			ScrapedAt: now,
			LastSeen:  now,
			ExpiresAt: expiresAt,
		})
	}
	return out, nil
}

func scrapeBensBargainsRSS(ctx context.Context, client *http.Client) ([]ScrapedDeal, error) {
	raw, err := fetchBody(ctx, client, "https://bensbargains.com/rss/")
	if err != nil {
		return nil, err
	}
	var feed rssFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	var out []ScrapedDeal
	for _, it := range feed.Channel.Items {
		title := cleanText(it.Title)
		if title == "" {
			continue
		}
		img := extractImg(it.Description)
		if strings.HasPrefix(img, "//") {
			img = "https:" + img
		}
		plainDesc := cleanText(reHTMLTag.ReplaceAllString(it.Description, " "))
		store := detectStore(title + " " + plainDesc)
		if !strings.EqualFold(store, "Amazon") {
			continue
		}
		price := extractFirstPrice(title)
		pct := extractDiscount(title + " " + plainDesc)
		asin := extractASIN(it.Description)
		destURL := buildDealURL("Amazon", asin, title, "")

		out = append(out, ScrapedDeal{
			ID:        "bb:" + slugID(it.GUID, title),
			Name:      title,
			Note:      trimNote(plainDesc, price, store),
			Dept:      inferDept(title + " " + plainDesc),
			ASIN:      asin,
			Discount:  pct,
			Price:     price,
			Store:     store,
			Source:    "Ben's Bargains",
			Image:     img,
			Brand:     detectBrand(title, store),
			URL:       destURL,
			ScrapedAt: now,
			LastSeen:  now,
		})
	}
	return out, nil
}

func cleanText(s string) string {
	s = html.UnescapeString(s)
	return strings.TrimSpace(reSpace.ReplaceAllString(s, " "))
}

func extractImg(s string) string {
	m := reImgSrc.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return html.UnescapeString(m[1])
}

func extractASIN(s string) string {
	m := reASIN.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func extractFirstPrice(s string) string {
	m := rePrice.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return "$" + m[1]
}

func extractDiscount(s string) int {
	if m := rePctOff.FindStringSubmatch(s); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n < 95 {
			return n
		}
	}
	matches := rePrice.FindAllStringSubmatch(s, 3)
	if len(matches) >= 2 {
		p1, err1 := strconv.ParseFloat(strings.ReplaceAll(matches[0][1], ",", ""), 64)
		p2, err2 := strconv.ParseFloat(strings.ReplaceAll(matches[1][1], ",", ""), 64)
		if err1 == nil && err2 == nil && p1 > 0 && p2 > p1 {
			pct := int(((p2 - p1) / p2) * 100)
			if pct >= 5 && pct < 95 {
				return pct
			}
		}
	}
	return 25
}

func detectStore(s string) string {
	lower := strings.ToLower(s)
	for _, st := range knownStores {
		if strings.Contains(lower, strings.ToLower(st)) {
			return st
		}
	}
	return ""
}

func detectBrand(title, fallbackStore string) string {
	lower := strings.ToLower(title)
	for _, b := range knownBrands {
		if strings.Contains(lower, strings.ToLower(b)) {
			return b
		}
	}
	words := strings.Fields(title)
	for _, w := range words {
		w = strings.Trim(w, `":,-()[]`)
		if len(w) >= 3 && !strings.HasPrefix(w, "$") && !strings.HasSuffix(w, "%") {
			low := strings.ToLower(w)
			if low == "select" || low == "prime" || low == "new" || low == "the" || low == "for" || low == "with" {
				continue
			}
			return w
		}
	}
	if fallbackStore != "" {
		return fallbackStore
	}
	return "Deal"
}

func buildDealURL(store, asin, title, fallback string) string {
	if strings.EqualFold(store, "Amazon") {
		if asin != "" {
			return affiliateURL(asin)
		}
		q := cleanSearchQuery(title)
		return fmt.Sprintf("https://www.amazon.com/s?k=%s&tag=%s", url.QueryEscape(q), AffiliateTag)
	}
	q := url.QueryEscape(cleanSearchQuery(title))
	switch strings.ToLower(store) {
	case "best buy":
		return "https://www.bestbuy.com/site/searchpage.jsp?st=" + q
	case "walmart":
		return "https://www.walmart.com/search?q=" + q
	case "target":
		return "https://www.target.com/s?searchTerm=" + q
	case "home depot":
		return "https://www.homedepot.com/s/" + q
	case "lowe's":
		return "https://www.lowes.com/search?searchTerm=" + q
	case "ebay":
		return "https://www.ebay.com/sch/i.html?_nkw=" + q
	case "nike":
		return "https://www.nike.com/w?q=" + q
	case "newegg":
		return "https://www.newegg.com/p/pl?d=" + q
	}
	if fallback != "" {
		return fallback
	}
	return fmt.Sprintf("https://www.amazon.com/s?k=%s&tag=%s", q, AffiliateTag)
}

func cleanSearchQuery(title string) string {
	q := rePrice.ReplaceAllString(title, "")
	q = strings.ReplaceAll(q, "free shipping", "")
	q = strings.ReplaceAll(q, "Free S&H", "")
	q = reSpace.ReplaceAllString(q, " ")
	q = strings.TrimSpace(q)
	if len(q) > 75 {
		q = q[:75]
	}
	return q
}

func trimNote(desc, price, store string) string {
	prefix := ""
	if price != "" && store != "" {
		prefix = price + " at " + store + " — "
	} else if store != "" {
		prefix = store + " — "
	}
	if len(desc) > 110 {
		desc = desc[:107] + "..."
	}
	return prefix + desc
}

func inferDept(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "laptop") || strings.Contains(l, "ssd") || strings.Contains(l, "ryzen") || strings.Contains(l, "monitor") || strings.Contains(l, "thinkpad") || strings.Contains(l, "macbook") || strings.Contains(l, "desktop") || strings.Contains(l, "gpu"):
		return "computers"
	case strings.Contains(l, "oled") || strings.Contains(l, "tv") || strings.Contains(l, "headphone") || strings.Contains(l, "speaker") || strings.Contains(l, "soundbar") || strings.Contains(l, "airpods") || strings.Contains(l, "blu-ray"):
		return "tv"
	case strings.Contains(l, "ps5") || strings.Contains(l, "xbox") || strings.Contains(l, "nintendo") || strings.Contains(l, "switch") || strings.Contains(l, "gaming"):
		return "games"
	case strings.Contains(l, "lego") || strings.Contains(l, "toy") || strings.Contains(l, "kids") || strings.Contains(l, "game"):
		return "kids"
	case strings.Contains(l, "shoe") || strings.Contains(l, "sneaker") || strings.Contains(l, "jacket") || strings.Contains(l, "jeans") || strings.Contains(l, "nike") || strings.Contains(l, "apparel"):
		return "fashion"
	case strings.Contains(l, "wrench") || strings.Contains(l, "saw") || strings.Contains(l, "drill") || strings.Contains(l, "dewalt") || strings.Contains(l, "milwaukee") || strings.Contains(l, "ryobi") || strings.Contains(l, "jack") || strings.Contains(l, "automotive"):
		return "tools"
	case strings.Contains(l, "kitchen") || strings.Contains(l, "coffee") || strings.Contains(l, "mug") || strings.Contains(l, "refrigerator") || strings.Contains(l, "dishwasher") || strings.Contains(l, "air fryer"):
		return "kitchen"
	case strings.Contains(l, "camera") || strings.Contains(l, "doorbell") || strings.Contains(l, "wifi") || strings.Contains(l, "wi-fi") || strings.Contains(l, "smart"):
		return "smarthome"
	case strings.Contains(l, "iphone") || strings.Contains(l, "watch") || strings.Contains(l, "charger") || strings.Contains(l, "usb-c") || strings.Contains(l, "phone"):
		return "mobile"
	case strings.Contains(l, "flight") || strings.Contains(l, "luggage") || strings.Contains(l, "backpack") || strings.Contains(l, "travel"):
		return "travel"
	default:
		return "home"
	}
}

func isAmazonAffiliateDeal(d ScrapedDeal) bool {
	return strings.EqualFold(d.Store, "Amazon") &&
		strings.Contains(d.URL, "amazon.com/") &&
		strings.Contains(d.URL, "tag="+AffiliateTag)
}

func slugID(guid, title string) string {
	s := guid
	if s == "" {
		s = title
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func MergeCatalog(base *Catalog, scraped []ScrapedDeal) *Catalog {
	if len(scraped) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base.Deals)+len(scraped))
	deals := make([]Deal, 0, len(scraped)+len(base.Deals))

	// Live scraped deals take priority; only fall back to static base seed if
	// live scraped deals are sparse (<50) so expired static deals don't linger.
	for _, sd := range scraped {
		k := strings.ToLower(strings.TrimSpace(sd.Name))
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		asin := sd.ASIN
		if asin == "" {
			asin = sd.ID
		}
		deals = append(deals, Deal{
			Name:     sd.Name,
			Note:     sd.Note,
			Dept:     sd.Dept,
			ASIN:     asin,
			Discount: sd.Discount,
			Image:    sd.Image,
			Brand:    sd.Brand,
			URL:      sd.URL,
			Store:    sd.Store,
			IsLive:   true,
		})
	}

	if len(deals) < 50 {
		for _, d := range base.Deals {
			k := strings.ToLower(strings.TrimSpace(d.Name))
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			deals = append(deals, d)
		}
	}

	sort.Slice(deals, func(i, j int) bool {
		if deals[i].Discount != deals[j].Discount {
			return deals[i].Discount > deals[j].Discount
		}
		return deals[i].Name < deals[j].Name
	})

	brandSet := make(map[string]struct{})
	deptCounts := make(map[string]int)
	deals50 := 0
	for _, d := range deals {
		brandSet[d.Brand] = struct{}{}
		deptCounts[d.Dept]++
		if d.Discount >= 50 {
			deals50++
		}
	}

	depts := make([]Dept, 0, len(base.DeptMap))
	for _, d := range base.Depts {
		if c := deptCounts[d.Key]; c > 0 {
			depts = append(depts, Dept{Key: d.Key, Name: d.Name, Count: c})
		}
	}

	return &Catalog{
		Deals:      deals,
		Depts:      depts,
		DeptMap:    base.DeptMap,
		TotalDeals: len(deals),
		TotalBrand: len(brandSet),
		Deals50:    deals50,
	}
}
