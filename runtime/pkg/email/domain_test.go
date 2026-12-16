package email

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckDMARC(t *testing.T) {
	cases := []struct {
		name    string
		domain  string
		records map[string][]string
		want    DMARCCheck
	}{
		{
			name:    "record on the domain",
			domain:  "acme.com",
			records: map[string][]string{"_dmarc.acme.com": {"v=DMARC1; p=quarantine; rua=mailto:dmarc@acme.com"}},
			want:    DMARCCheck{Domain: "acme.com", Record: "v=DMARC1; p=quarantine; rua=mailto:dmarc@acme.com", Policy: "quarantine"},
		},
		{
			name:    "whitespace and case",
			domain:  "Acme.com.",
			records: map[string][]string{"_dmarc.acme.com": {"something else", "v = dmarc1 ;P=Reject"}},
			want:    DMARCCheck{Domain: "acme.com", Record: "v = dmarc1 ;P=Reject", Policy: "reject"},
		},
		{
			name:    "subdomain uses the organizational domain's subdomain policy",
			domain:  "reports.acme.co.uk",
			records: map[string][]string{"_dmarc.acme.co.uk": {"v=DMARC1; p=reject; sp=none"}},
			want:    DMARCCheck{Domain: "acme.co.uk", Record: "v=DMARC1; p=reject; sp=none", Policy: "none"},
		},
		{
			name:    "subdomain uses the organizational domain's policy",
			domain:  "reports.acme.com",
			records: map[string][]string{"_dmarc.acme.com": {"v=DMARC1; p=reject"}},
			want:    DMARCCheck{Domain: "acme.com", Record: "v=DMARC1; p=reject", Policy: "reject"},
		},
		{
			name:    "no record",
			domain:  "reports.acme.com",
			records: map[string][]string{"_dmarc.acme.com": {"v=spf1 -all"}},
			want:    DMARCCheck{Domain: "reports.acme.com"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckDMARC(context.Background(), fakeLookupTXT(c.records), c.domain)
			require.NoError(t, got.Err)
			require.Equal(t, c.want, *got)
		})
	}

	t.Run("lookup error", func(t *testing.T) {
		lookup := func(ctx context.Context, domain string) ([]string, error) {
			return nil, errors.New("server misbehaving")
		}
		got := CheckDMARC(context.Background(), lookup, "acme.com")
		require.ErrorContains(t, got.Err, "failed to look up the TXT records of _dmarc.acme.com")
	})

	t.Run("more than one record", func(t *testing.T) {
		lookup := fakeLookupTXT(map[string][]string{"_dmarc.acme.com": {"v=DMARC1; p=reject", "v=DMARC1; p=none"}})
		got := CheckDMARC(context.Background(), lookup, "acme.com")
		require.ErrorContains(t, got.Err, "_dmarc.acme.com has 2 DMARC records")
		require.Empty(t, got.Policy)
	})
}

// fakeLookupTXT returns a LookupTXTFunc that answers from records, and returns a not-found error for other domains.
func fakeLookupTXT(records map[string][]string) LookupTXTFunc {
	return func(ctx context.Context, domain string) ([]string, error) {
		txts, ok := records[domain]
		if !ok {
			return nil, &net.DNSError{Err: "no such host", Name: domain, IsNotFound: true}
		}
		return txts, nil
	}
}
