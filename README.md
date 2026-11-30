# DealBurrito (`dealburrito.com`)

Curated Cyber Monday & Amazon deals web app written in Go, with user accounts, brand/category/deal following, mobile drawer navigation, and SQLite persistence.

Every outbound Amazon link uses affiliate tag `southgageek-20`.

## Local Development

```bash
go run .
```

The server listens on `http://localhost:8080` and creates `dealburrito.db` in the working directory.

Environment variables:
- `PORT` (default `8080`)
- `DB_PATH` (default `dealburrito.db`)

## VPS Deployment (`dealburrito.com`)

1. Point DNS `A` records for `dealburrito.com` and `www.dealburrito.com` to your VPS IP.
2. On the VPS (Ubuntu/Debian):
   ```bash
   sudo apt update && sudo apt install -y golang-go caddy git
   sudo git clone https://github.com/lukegvoigt/dealburrito.git /opt/dealburrito
   cd /opt/dealburrito
   sudo go build -trimpath -ldflags="-s -w" -o dealburrito .
   sudo mkdir -p /var/lib/dealburrito
   sudo chown -R www-data:www-data /var/lib/dealburrito /opt/dealburrito
   ```
3. Install systemd service + Caddy HTTPS:
   ```bash
   sudo cp deploy/dealburrito.service /etc/systemd/system/
   sudo systemctl enable --now dealburrito
   sudo cp Caddyfile /etc/caddy/Caddyfile
   sudo systemctl reload caddy
   ```
Caddy automatically provisions and renews Let's Encrypt TLS certificates for `dealburrito.com`.
