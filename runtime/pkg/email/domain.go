package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// LookupTXTFunc looks up the TXT records of a domain, like net.Resolver.LookupTXT.
type LookupTXTFunc func(ctx context.Context, domain string) ([]string, error)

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

// lookupDMARC returns the DMARC record of domain, or an empty string if it has none.
func lookupDMARC(ctx context.Context, lookupTXT LookupTXTFunc, domain string) (string, error) {
	txts, err := lookupTXTRecords(ctx, lookupTXT, "_dmarc."+domain)
	if err != nil {
		return "", err
	}
	var records []string
	for _, txt := range txts {
		if isDMARCRecord(txt) {
			records = append(records, txt)
		}
	}
	if len(records) > 1 {
		return "", fmt.Errorf("_dmarc.%s has %d DMARC records; receivers ignore all of them when there's more than one", domain, len(records))
	}
	if len(records) == 0 {
		return "", nil
	}
	return records[0], nil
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
