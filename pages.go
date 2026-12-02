package main

type InfoSection struct {
	Heading string
	Paras   []string
	Bullets []string
}

type InfoPage struct {
	Slug        string
	Title       string
	MetaTitle   string
	MetaDesc    string
	Eyebrow     string
	Intro       string
	LastUpdated string
	Sections    []InfoSection
}

func GetInfoPages() map[string]InfoPage {
	return map[string]InfoPage{
		"about": {
			Slug:        "about",
			Title:       "About DealBurrito",
			MetaTitle:   "About DealBurrito — Editorial Standards & How We Pick Products",
			MetaDesc:    "Learn how DealBurrito researches products, writes original buying guides, and avoids fake markdowns and no-name clutter.",
			Eyebrow:     "About Us",
			Intro:       "DealBurrito is an independent shopping guide and curated Amazon product catalog built for everyday buyers who want straightforward recommendations without digging through hundreds of no-name listings or inflated markdown badges.",
			LastUpdated: "December 2026",
			Sections: []InfoSection{
				{
					Heading: "Why we built DealBurrito",
					Paras: []string{
						"Shopping online has gotten noisier, not easier. Search results are crowded with look-alike private-label clones, confusing model numbers, and inflated list prices that make ordinary products look like massive bargains.",
						"We created DealBurrito to keep things simple: a focused catalog of well-established brands across 17 everyday categories, paired with plain-English buying guides that explain which specs actually matter and which features you can safely skip.",
					},
				},
				{
					Heading: "How we choose products and write guides",
					Paras: []string{
						"Every guide and product note on DealBurrito is written originally for this site. Rather than republishing automated third-party deal feeds or chasing temporary hype, we focus on evergreen staples and practical upgrades.",
					},
					Bullets: []string{
						"Established manufacturers with reliable warranty, replacement-part, and firmware support.",
						"Clear practical trade-offs—we call out subscription requirements, sizing quirks, and compatibility details before you click.",
						"Honest pricing practices—we do not display static or guessed prices; clicking through sends you straight to Amazon.com to check today's live price and availability.",
						"No paid placements or sponsored rankings—brands cannot pay to appear in our curated catalog or buying guides.",
					},
				},
				{
					Heading: "How accounts and following work",
					Paras: []string{
						"Optional free DealBurrito accounts let you follow favorite brands, bookmark categories, and save products to a personal reading shortlist so you can revisit them whenever you are ready to shop. DealBurrito is an editorial discovery tool and does not operate an automated price-tracking or price-alerting service.",
					},
				},
				{
					Heading: "Questions or corrections",
					Paras: []string{
						"Spot a discontinued model, broken link, or detail we should update? Visit our Contact page to reach the DealBurrito team directly.",
					},
				},
			},
		},
		"disclosure": {
			Slug:        "disclosure",
			Title:       "Affiliate & Editorial Disclosure",
			MetaTitle:   "Affiliate Disclosure — DealBurrito",
			MetaDesc:    "DealBurrito's Amazon Associates affiliate disclosure, FTC transparency policy, and pricing accuracy notice.",
			Eyebrow:     "Transparency",
			Intro:       "As an Amazon Associate I earn from qualifying purchases.",
			LastUpdated: "December 2026",
			Sections: []InfoSection{
				{
					Heading: "Amazon Associates participation",
					Paras: []string{
						"DealBurrito (dealburrito.com) is a participant in the Amazon Services LLC Associates Program, an affiliate advertising program designed to provide a means for sites to earn advertising fees by advertising and linking to Amazon.com.",
						"When you click an outbound product link on DealBurrito and complete a qualifying purchase on Amazon.com, DealBurrito may receive a referral commission from Amazon at no additional cost to you.",
					},
				},
				{
					Heading: "FTC compliance & editorial independence",
					Paras: []string{
						"In accordance with the U.S. Federal Trade Commission (FTC) guidelines concerning endorsements and testimonials, we disclose our affiliate relationships clearly across our homepage, buying guides, category pages, and footer.",
						"Our affiliate relationship does not determine which products we recommend or how we evaluate trade-offs in our buying guides. We do not accept payment from brands or sellers in exchange for inclusion or favorable commentary.",
					},
				},
				{
					Heading: "Pricing & availability notice",
					Paras: []string{
						"Prices, promotions, seller offers, and stock availability on Amazon.com can change at any time without notice. DealBurrito does not control or guarantee the price or availability of any product sold by Amazon or third-party merchants. Always verify the current price, shipping terms, and seller details directly on Amazon.com before completing your order.",
					},
				},
				{
					Heading: "Trademarks",
					Paras: []string{
						"Amazon, Kindle, Echo, Fire, Blink, Ring, eero, and related marks are trademarks of Amazon.com, Inc. or its affiliates. All other brand and product names referenced on DealBurrito are trademarks of their respective owners. DealBurrito is an independent publication and is not endorsed by or affiliated with any featured manufacturer.",
					},
				},
			},
		},
		"privacy": {
			Slug:        "privacy",
			Title:       "Privacy Policy",
			MetaTitle:   "Privacy Policy — DealBurrito",
			MetaDesc:    "How DealBurrito collects, uses, and protects your account information, cookies, and third-party affiliate partner data.",
			Eyebrow:     "Legal",
			Intro:       "This Privacy Policy explains how DealBurrito (dealburrito.com) collects, uses, stores, and discloses information when you visit our website or create an optional account.",
			LastUpdated: "December 2026",
			Sections: []InfoSection{
				{
					Heading: "1. Information we collect",
					Paras: []string{
						"You can browse DealBurrito's buying guides and curated product catalog without creating an account. If you choose to register for an optional free account, we collect only the information needed to provide your saved feed:",
					},
					Bullets: []string{
						"Account details: username, email address, and a securely salted bcrypt password hash (we never store plain-text passwords).",
						"Saved preferences: brands, categories, and product ASINs you choose to follow or save inside your DealBurrito account.",
						"Basic server logs: standard HTTP request metadata (such as IP address, user agent, and requested path) used solely for security, uptime, and abuse prevention.",
					},
				},
				{
					Heading: "2. Cookies, third-party partners & affiliate tracking",
					Paras: []string{
						"DealBurrito uses an essential first-party HTTP-only session cookie (db_session) only when you sign in, so your browser stays authenticated across pages.",
						"Third parties—including Amazon.com, Inc. and other affiliate partners or advertisers—may serve content or advertisements, collect information directly from visitors, and place or recognize cookies, pixels, or similar tracking technologies on your browser when you click outbound affiliate links or visit partner websites.",
						"Once you click an outbound link to Amazon.com or another external website, your visit is governed by that website's own privacy notice and cookie settings.",
					},
				},
				{
					Heading: "3. Your privacy choices & opting out",
					Paras: []string{
						"You have choices regarding cookies, interest-based advertising, and your account data:",
					},
					Bullets: []string{
						"Browser cookie controls: Most web browsers allow you to block, limit, or clear first-party and third-party cookies in browser privacy settings.",
						"Amazon advertising preferences: You can manage Amazon interest-based advertising choices directly in your Amazon account Advertising Preferences page (amazon.com/adprefs).",
						"Industry opt-out tools: U.S. visitors can opt out of participating interest-based advertising networks via the Digital Advertising Alliance (optout.aboutads.info) or Network Advertising Initiative (optout.networkadvertising.org).",
						"Account deletion: You may request deletion of your DealBurrito account and saved preferences at any time by emailing hello@dealburrito.com from your registered email address.",
					},
				},
				{
					Heading: "4. How we use & share information",
					Paras: []string{
						"We use your account information strictly to authenticate your session and display the brands, categories, and items you chose to follow. We do not sell your personal information, email address, or browsing history to third-party data brokers.",
						"We may disclose limited information only if required by law, court order, or to protect the security and integrity of our service.",
					},
				},
				{
					Heading: "5. Children's privacy (COPPA)",
					Paras: []string{
						"DealBurrito is intended for a general adult shopping audience and is not directed to children under the age of 13. We do not knowingly collect, use, or disclose personal information from children under 13. If you believe a child has registered an account, contact us immediately and we will delete the record.",
					},
				},
				{
					Heading: "6. Policy updates & contact",
					Paras: []string{
						"We may update this Privacy Policy as our features or legal obligations evolve. Material changes will be reflected by the updated date at the top of this page. For privacy questions or data deletion requests, contact hello@dealburrito.com.",
					},
				},
			},
		},
		"terms": {
			Slug:        "terms",
			Title:       "Terms of Use",
			MetaTitle:   "Terms of Use — DealBurrito",
			MetaDesc:    "Terms and conditions governing use of DealBurrito.com, user accounts, editorial content, and outbound retailer links.",
			Eyebrow:     "Legal",
			Intro:       "By accessing or using DealBurrito (dealburrito.com), you agree to these Terms of Use. If you do not agree, please discontinue use of the site.",
			LastUpdated: "December 2026",
			Sections: []InfoSection{
				{
					Heading: "1. Informational & editorial purpose",
					Paras: []string{
						"DealBurrito provides original buying guides, product summaries, and outbound links to Amazon.com for general informational purposes. DealBurrito is not a retailer, does not sell or ship products directly, and is not a party to any purchase transaction you make on Amazon.com or any other third-party site.",
					},
				},
				{
					Heading: "2. Third-party prices, availability & warranties",
					Paras: []string{
						"All product prices, specifications, seller terms, warranties, returns, and stock availability are controlled exclusively by Amazon.com or the respective third-party merchant and may change at any time. Always confirm details directly on the retailer's checkout page before purchasing.",
					},
				},
				{
					Heading: "3. User accounts & acceptable use",
					Paras: []string{
						"If you create a DealBurrito account, you are responsible for safeguarding your login credentials and for activity under your account. You agree not to automate account creation, scrape or overload our servers, attempt unauthorized access, or use the site for unlawful purposes.",
					},
				},
				{
					Heading: "4. Intellectual property",
					Paras: []string{
						"DealBurrito's original articles, buying guides, product commentary, design, and brand assets are owned by DealBurrito and protected by applicable copyright and trademark laws. You may share links to our pages, but you may not republish our editorial guides or catalog text in bulk without written permission.",
					},
				},
				{
					Heading: "5. Disclaimer & limitation of liability",
					Paras: []string{
						"DealBurrito is provided on an 'as is' and 'as available' basis without warranties of any kind, express or implied. To the fullest extent permitted by law, DealBurrito will not be liable for any indirect, incidental, or consequential damages arising from your use of the site or any purchase made through third-party links.",
					},
				},
			},
		},
		"contact": {
			Slug:        "contact",
			Title:       "Contact DealBurrito",
			MetaTitle:   "Contact Us — DealBurrito",
			MetaDesc:    "Reach the DealBurrito team for editorial corrections, broken link reports, product suggestions, or privacy requests.",
			Eyebrow:     "Get in Touch",
			Intro:       "Have a question about a buying guide, spotted a broken product link, or need help with your DealBurrito account? We'd love to hear from you.",
			LastUpdated: "December 2026",
			Sections: []InfoSection{
				{
					Heading: "Direct email",
					Paras: []string{
						"Reach us anytime at hello@dealburrito.com. We review reader messages regularly and prioritize broken-link reports, product corrections, and account privacy requests.",
					},
					Bullets: []string{
						"Editorial corrections or outdated model numbers: include the page URL and product name.",
						"Privacy & account deletion requests: email us from the address registered to your DealBurrito account.",
						"General suggestions: tell us which product category or buying guide you want us to cover next.",
					},
				},
				{
					Heading: "Note on sponsored placements",
					Paras: []string{
						"DealBurrito does not sell sponsored product placements, paid links, or guaranteed favorable coverage. Our editorial recommendations are selected independently based on brand reliability and practical buyer value.",
					},
				},
			},
		},
	}
}
