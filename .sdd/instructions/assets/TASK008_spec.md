## Specification: TASK008
Add the anti-SSRF validator in llm/ssrf.go, changing unrestricted provider destinations to production HTTPS-only destinations that reject private, loopback, and link-local IP addresses.
Validate the actual outbound destination in llm/ssrf.go so DNS resolution and redirect handling cannot bypass the production destination restrictions.
Provide an explicit test-only override in llm/ssrf.go for httptest.Server, without enabling non-HTTPS or local destinations in production.