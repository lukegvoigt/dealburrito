# DealBurrito (`dealburrito.com`)

Independent shopping guides and curated Amazon product catalog written in Go, with 12 original buying guides, 17 server-rendered category pages, user accounts, brand/category/pick following, and bbolt persistence.

Every outbound Amazon link uses affiliate tag `southgageek-20` (override via `AMAZON_ASSOCIATE_TAG`).

## Amazon Associates & Creators API Compliance

This codebase is structured to comply with the Amazon Associates Operating Agreement and Program Policies before and after Creators API approval:

- **Pre-API Editorial Mode (default):** No third-party scraping, no unauthorized `m.media-amazon.com` or competitor hotlinked images, no static/guessed prices, no stale `% off` claims, and no price-tracking/price-alerting features.
- **Original Content:** 12 original buying guides (`/guides/...`), 17 indexable category hubs (`/category/...`), and original product notes across 102 vetted staples.
- **Required Disclosures & Legal Pages:** Verbatim Amazon Associate disclosure (*"As an Amazon Associate I earn from qualifying purchases."*) with zero support-solicitation language, plus `/about`, `/disclosure`, `/privacy` (including Section 3(e) third-party cookie & opt-out disclosures), `/terms`, and `/contact`.
- **Legacy Cleanup:** On startup, `ClearLegacyScrapedDeals()` purges any old `scraped_deals` bucket entries from `dealburrito.db` while keeping user accounts, sessions, and follows intact.
- **Creators API Readiness:** Once your Associates account is fully approved (after 3+ organic qualifying sales in 180 days) and reaches **10+ qualifying sales in 30 days**, set `AMAZON_CREATORS_CREDENTIAL_ID` and `AMAZON_CREATORS_CREDENTIAL_SECRET`. Cached API offers automatically enforce `<24h` expiration (`MaxLiveOfferAge = 23h`).

## Local Development

```bash
go test ./...
go run .
```

The server listens on `http://localhost:8080` and creates `dealburrito.db` in the working directory.

Environment variables:
- `PORT` (default `8080`)
- `DB_PATH` (default `dealburrito.db`)
- `AMAZON_ASSOCIATE_TAG` (default `southgageek-20`)
- `AMAZON_CREATORS_CREDENTIAL_ID` (optional, after Creators API approval)
- `AMAZON_CREATORS_CREDENTIAL_SECRET` (optional, after Creators API approval)

## VPS Deployment (`dealburrito.com`)

1. Point DNS `A` records for `dealburrito.com` and `www.dealburrito.com` to your VPS IP.
2. On the VPS (Ubuntu/Debian):
   ```bash
   cd /opt/dealburrito
   sudo git pull
   sudo rm -f /opt/dealburrito/scripts/scrapling_deals.py
   sudo go build -trimpath -ldflags="-s -w" -o dealburrito .
   sudo cp Caddyfile /etc/caddy/Caddyfile
   sudo systemctl reload caddy
   sudo systemctl restart dealburrito
   ```
3. Verify `https://dealburrito.com/api/status`, `https://dealburrito.com/robots.txt`, and `https://dealburrito.com/sitemap.xml`, then submit `https://dealburrito.com/sitemap.xml` in Google Search Console.
