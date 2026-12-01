package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const AffiliateTag = "southgageek-20"
const MinDiscount = 40

type RawDataset struct {
	Depts [][]string `json:"depts"`
	Deals []RawDeal  `json:"deals"`
}

type RawDeal struct {
	N  string `json:"n"`
	O  string `json:"o"`
	D  string `json:"d"`
	A  string `json:"a"`
	P  int    `json:"p"`
	I  string `json:"i"`
	B  string `json:"b"`
	BF bool   `json:"bf"`
}

type Dept struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type Deal struct {
	Name     string `json:"n"`
	Note     string `json:"o"`
	Dept     string `json:"d"`
	ASIN     string `json:"a"`
	Discount int    `json:"p"`
	Image    string `json:"i"`
	Brand    string `json:"b"`
	URL      string `json:"u"`
	Store    string `json:"store,omitempty"`
	IsLive   bool   `json:"live,omitempty"`
}

type Catalog struct {
	Deals      []Deal            `json:"deals"`
	Depts      []Dept            `json:"depts"`
	DeptMap    map[string]string `json:"deptMap"`
	TotalDeals int               `json:"totalDeals"`
	TotalBrand int               `json:"totalBrands"`
	Deals50    int               `json:"deals50"`
}

func affiliateURL(asin string) string {
	return fmt.Sprintf("https://www.amazon.com/dp/%s?tag=%s&linkCode=ogi&th=1&psc=1", asin, AffiliateTag)
}

func LoadCatalog(rawJSON []byte) (*Catalog, error) {
	// Strip UTF-8 BOM if present
	rawJSON = []byte(strings.TrimPrefix(string(rawJSON), "\uFEFF"))

	var raw RawDataset
	if err := json.Unmarshal(rawJSON, &raw); err != nil {
		return nil, fmt.Errorf("parse deals.json: %w", err)
	}

	byName := make(map[string]RawDeal)
	for _, d := range raw.Deals {
		if d.P < MinDiscount {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(d.N))
		if prev, ok := byName[k]; !ok || d.P > prev.P {
			byName[k] = d
		}
	}

	deals := make([]Deal, 0, len(byName))
	brandSet := make(map[string]struct{})
	deptCounts := make(map[string]int)
	deals50 := 0

	for _, d := range byName {
		deals = append(deals, Deal{
			Name:     d.N,
			Note:     d.O,
			Dept:     d.D,
			ASIN:     d.A,
			Discount: d.P,
			Image:    d.I,
			Brand:    d.B,
			URL:      affiliateURL(d.A),
		})
		brandSet[d.B] = struct{}{}
		deptCounts[d.D]++
		if d.P >= 50 {
			deals50++
		}
	}

	sort.Slice(deals, func(i, j int) bool {
		if deals[i].Discount != deals[j].Discount {
			return deals[i].Discount > deals[j].Discount
		}
		return deals[i].Name < deals[j].Name
	})

	deptMap := make(map[string]string, len(raw.Depts))
	depts := make([]Dept, 0, len(raw.Depts))
	for _, pair := range raw.Depts {
		if len(pair) < 2 {
			continue
		}
		k, name := pair[0], pair[1]
		deptMap[k] = name
		if c := deptCounts[k]; c > 0 {
			depts = append(depts, Dept{Key: k, Name: name, Count: c})
		}
	}

	return &Catalog{
		Deals:      deals,
		Depts:      depts,
		DeptMap:    deptMap,
		TotalDeals: len(deals),
		TotalBrand: len(brandSet),
		Deals50:    deals50,
	}, nil
}
