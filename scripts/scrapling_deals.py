#!/usr/bin/env python3
"""Scrapling-powered deal fetcher for DealBurrito.

Outputs a JSON array of deal objects on stdout so Go's scraper.go can merge
them into bbolt and the live catalog.
"""

import json
import re
import sys
from datetime import datetime, timezone
from urllib.parse import urljoin

from scrapling.fetchers import Fetcher

AFF_TAG = "southgageek-20"
MIN_PCT = 40


def amazon_dp(asin: str) -> str:
    return f"https://www.amazon.com/dp/{asin}?tag={AFF_TAG}&linkCode=ogi&th=1&psc=1"


def scrape_smartvaluechoice() -> list[dict]:
    url = "https://smartvaluechoice.com/cyber-monday-deals-hub/"
    resp = Fetcher.get(url, impersonate="chrome", stealthy_headers=True, timeout=20)
    raw = resp.css("#svch-data::text").get()
    if not raw:
        return []
    payload = json.loads(raw)
    now = datetime.now(timezone.utc).isoformat()
    out = []
    for d in payload.get("deals", []):
        pct = int(d.get("p") or 0)
        asin = (d.get("a") or "").strip()
        name = (d.get("n") or "").strip()
        if pct < MIN_PCT or not asin or not name:
            continue
        out.append({
            "id": f"svch:{asin}",
            "n": name,
            "o": (d.get("o") or "").strip(),
            "d": (d.get("d") or "home").strip(),
            "a": asin,
            "p": pct,
            "store": "Amazon",
            "source": "SmartValueChoice",
            "i": (d.get("i") or "").strip(),
            "b": (d.get("b") or "Amazon").strip(),
            "u": amazon_dp(asin),
            "scrapedAt": now,
        })
    return out


def scrape_woot() -> list[dict]:
    url = "https://www.woot.com/"
    resp = Fetcher.get(url, impersonate="chrome", stealthy_headers=True, timeout=20)
    now = datetime.now(timezone.utc).isoformat()
    out = []
    seen = set()
    for a in resp.css('a[href*="/offers/"]'):
        href = (a.attrib.get("href") or "").strip()
        if not href or "/offers/" not in href:
            continue
        full = urljoin(url, href.split("?")[0])
        if full in seen:
            continue
        title = " ".join((a.css("::text").getall() or [])).strip()
        title = re.sub(r"\s+", " ", title)
        if len(title) < 12 or len(title) > 140:
            continue
        seen.add(full)
        img = a.css("img::attr(src)").get() or ""
        out.append({
            "id": f"woot:{full}",
            "n": title,
            "o": "Daily deal on Woot!",
            "d": "home",
            "a": "",
            "p": 40,
            "store": "Woot!",
            "source": "Woot",
            "i": img,
            "b": "Woot!",
            "u": full,
            "scrapedAt": now,
        })
        if len(out) >= 20:
            break
    return out


def main() -> int:
    deals: list[dict] = []
    for fn in (scrape_smartvaluechoice, scrape_woot):
        try:
            deals.extend(fn())
        except Exception as exc:
            print(f"scrapling_deals {fn.__name__}: {exc}", file=sys.stderr)
    json.dump(deals, sys.stdout)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
