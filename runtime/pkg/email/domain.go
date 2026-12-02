package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// spfLookupLimit is the most DNS lookups an SPF check makes, which is the limit RFC 7208 sets for SPF evaluation.
const spfLookupLimit = 10

// providerSPFIncludes maps the SMTP hosts of common email providers to the SPF include their customers' domains need.
// A host matches an entry if it's the entry's domain or a subdomain of it.
var providerSPFIncludes = []struct {
	domain  string
	include string
}{
	{"sendgrid.net", "sendgrid.net"},
	{"amazonaws.com", "amazonses.com"},
	{"postmarkapp.com", "spf.mtasv.net"},
	{"mailgun.org", "mailgun.org"},
	{"gmail.com", "_spf.google.com"},
	{"googlemail.com", "_spf.google.com"},
	{"office365.com", "spf.protection.outlook.com"},
	{"outlook.com", "spf.protection.outlook.com"},
}

// LookupTXTFunc looks up the TXT records of a domain, like net.Resolver.LookupTXT.
type LookupTXTFunc func(ctx context.Context, domain string) ([]string, error)

// SPFCheck is the result of CheckSPF.
type SPFCheck struct {
	// Record is the domain's SPF record. It's empty if the domain has none.
	Record string
	// ExpectedInclude is the SPF include the SMTP server's provider needs. It's empty if the provider isn't known.
	ExpectedInclude string
	// IncludesExpected is true if the record includes ExpectedInclude, directly or through the records it includes.
	IncludesExpected bool
	// Err is the error looking up the record, if any. Finding no record isn't an error.
	Err error
}

// DMARCCheck is the result of CheckDMARC.
type DMARCCheck struct {
	// Domain is the domain the record was found for: the checked domain, or its organizational domain if the checked domain has none.
	Domain string
	// Record is the DMARC record. It's empty if there's none.
	Record string
	// Policy is the policy for emails that fail DMARC: "none", "quarantine" or "reject".
	Policy string
	// Err is the error looking up the record, if any. Finding no record isn't an error.
	Err error
}

// ProviderSPFInclude returns the SPF include that domains sending through the given SMTP host need,
// or an empty string if the host isn't a known provider's.
func ProviderSPFInclude(host string) string {
	host = normalizeDomain(host)
	for _, p := range providerSPFIncludes {
		if host == p.domain || strings.HasSuffix(host, "."+p.domain) {
			return p.include
		}
	}
	return ""
}

// CheckSPF looks up the SPF record of domain and checks whether it includes expectedInclude.
// It follows the record's includes and redirect, up to the lookup limit of SPF evaluation.
// If expectedInclude is empty, it only looks up the record.
func CheckSPF(ctx context.Context, lookupTXT LookupTXTFunc, domain, expectedInclude string) *SPFCheck {
	res := &SPFCheck{ExpectedInclude: normalizeDomain(expectedInclude)}

	record, err := lookupSPF(ctx, lookupTXT, domain)
	if err != nil {
		res.Err = err
		return res
	}
	res.Record = record
	if record == "" || res.ExpectedInclude == "" {
		return res
	}

	// Walk the records the domain's record refers to, breadth first.
	lookups := 1
	visited := map[string]bool{normalizeDomain(domain): true}
	queue := []string{record}
	for len(queue) > 0 {
		includes := spfIncludes(queue[0])
		queue = queue[1:]
		for _, include := range includes {
			if include == res.ExpectedInclude {
				res.IncludesExpected = true
				return res
			}
			if visited[include] || lookups >= spfLookupLimit {
				continue
			}
			visited[include] = true
			lookups++

			// Errors and missing records in included domains don't change the answer for the checked domain.
			r, err := lookupSPF(ctx, lookupTXT, include)
			if err == nil && r != "" {
				queue = append(queue, r)
			}
		}
	}
	return res
}

// CheckDMARC looks up the DMARC record of domain.
// If the domain has none, it looks up the record of its organizational domain, as receivers do.
func CheckDMARC(ctx context.Context, lookupTXT LookupTXTFunc, domain string) *DMARCCheck {
	domain = normalizeDomain(domain)
	res := &DMARCCheck{Domain: domain}

	record, err := lookupDMARC(ctx, lookupTXT, domain)
	if err != nil {
		res.Err = err
		return res
	}

	// Fall back to the organizational domain, whose record's subdomain policy applies.
	subdomainPolicy := false
	if record == "" {
		org, err := publicsuffix.EffectiveTLDPlusOne(domain)
		if err != nil || org == domain {
			return res
		}
		record, err = lookupDMARC(ctx, lookupTXT, org)
		if err != nil {
			res.Err = err
			return res
		}
		if record == "" {
			return res
		}
		res.Domain = org
		subdomainPolicy = true
	}

	res.Record = record
	res.Policy = dmarcPolicy(record, subdomainPolicy)
	return res
}

// lookupSPF returns the SPF record of domain, or an empty string if it has none.
func lookupSPF(ctx context.Context, lookupTXT LookupTXTFunc, domain string) (string, error) {
	txts, err := lookupTXTRecords(ctx, lookupTXT, domain)
	if err != nil {
		return "", err
	}
	var records []string
	for _, txt := range txts {
		if isSPFRecord(txt) {
			records = append(records, txt)
		}
	}
	if len(records) > 1 {
		return "", fmt.Errorf("%s has %d SPF records; receivers reject emails from domains with more than one", domain, len(records))
	}
	if len(records) == 0 {
		return "", nil
	}
	return records[0], nil
}

// lookupDMARC returns the DMARC record of domain, or an empty string if it has none.
func lookupDMARC(ctx context.Context, lookupTXT LookupTXTFunc, domain string) (string, error) {
	txts, err := lookupTXTRecords(ctx, lookupTXT, "_dmarc."+domain)
	if err != nil {
		return "", err
	}
	for _, txt := range txts {
		if isDMARCRecord(txt) {
			return txt, nil
		}
	}
	return "", nil
}

// lookupTXTRecords looks up the TXT records of domain, returning no records if the domain doesn't exist.
func lookupTXTRecords(ctx context.Context, lookupTXT LookupTXTFunc, domain string) ([]string, error) {
	txts, err := lookupTXT(ctx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to look up the TXT records of %s: %w", domain, err)
	}
	return txts, nil
}

// spfIncludes returns the domains an SPF record refers to with include mechanisms and its redirect modifier.
// It skips domains with macros, which can't be resolved without an email to evaluate.
func spfIncludes(record string) []string {
	var domains []string
	for _, term := range strings.Fields(record)[1:] {
		term = strings.ToLower(term)
		var domain string
		if d, ok := strings.CutPrefix(strings.TrimLeft(term, "+-~?"), "include:"); ok {
			domain = d
		} else if d, ok := strings.CutPrefix(term, "redirect="); ok {
			domain = d
		}
		if domain != "" && !strings.Contains(domain, "%") {
			domains = append(domains, normalizeDomain(domain))
		}
	}
	return domains
}

// dmarcPolicy returns the policy of a DMARC record.
// For a subdomain that uses its organizational domain's record, the record's subdomain policy applies if it has one.
func dmarcPolicy(record string, subdomain bool) string {
	var policy, subdomainPolicy string
	for _, tag := range strings.Split(record, ";") {
		key, val, ok := strings.Cut(tag, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "p":
			policy = strings.ToLower(strings.TrimSpace(val))
		case "sp":
			subdomainPolicy = strings.ToLower(strings.TrimSpace(val))
		}
	}
	if subdomain && subdomainPolicy != "" {
		return subdomainPolicy
	}
	return policy
}

// isSPFRecord returns true if a TXT record is an SPF record, which starts with the "v=spf1" version term.
func isSPFRecord(txt string) bool {
	txt = strings.ToLower(strings.TrimSpace(txt))
	return txt == "v=spf1" || strings.HasPrefix(txt, "v=spf1 ")
}

// isDMARCRecord returns true if a TXT record is a DMARC record, whose first tag is "v=DMARC1".
// Tags may have whitespace around the equals sign.
func isDMARCRecord(txt string) bool {
	tag, _, _ := strings.Cut(txt, ";")
	tag = strings.Join(strings.Fields(tag), "")
	return strings.EqualFold(tag, "v=DMARC1")
}

func normalizeDomain(domain string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
}
