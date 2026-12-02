package email

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProviderSPFInclude(t *testing.T) {
	cases := map[string]string{
		"smtp.sendgrid.net":                  "sendgrid.net",
		"email-smtp.us-east-1.amazonaws.com": "amazonses.com",
		"smtp.postmarkapp.com":               "spf.mtasv.net",
		"smtp.eu.mailgun.org":                "mailgun.org",
		"SMTP.Gmail.com.":                    "_spf.google.com",
		"smtp.office365.com":                 "spf.protection.outlook.com",
		"smtp.acme.com":                      "",
		"notsendgrid.net":                    "",
		"sendgrid.net.attacker.example.com":  "",
	}
	for host, want := range cases {
		require.Equal(t, want, ProviderSPFInclude(host), host)
	}
}

func TestCheckSPF(t *testing.T) {
	cases := []struct {
		name    string
		records map[string][]string
		include string
		want    SPFCheck
		wantErr string
	}{
		{
			name:    "direct include",
			records: map[string][]string{"acme.com": {"google-site-verification=abc", "v=spf1 include:sendgrid.net ~all"}},
			include: "sendgrid.net",
			want:    SPFCheck{Record: "v=spf1 include:sendgrid.net ~all", ExpectedInclude: "sendgrid.net", IncludesExpected: true},
		},
		{
			name: "nested include and redirect",
			records: map[string][]string{
				"acme.com":       {"v=spf1 redirect=_spf.acme.com"},
				"_spf.acme.com":  {"v=spf1 ip4:192.0.2.1 include:_mail.acme.com -all"},
				"_mail.acme.com": {"v=spf1 +include:SendGrid.net. -all"},
			},
			include: "sendgrid.net",
			want:    SPFCheck{Record: "v=spf1 redirect=_spf.acme.com", ExpectedInclude: "sendgrid.net", IncludesExpected: true},
		},
		{
			name:    "missing include",
			records: map[string][]string{"acme.com": {"v=spf1 include:_spf.google.com ~all"}, "_spf.google.com": {"v=spf1 ip4:192.0.2.0/24 ~all"}},
			include: "sendgrid.net",
			want:    SPFCheck{Record: "v=spf1 include:_spf.google.com ~all", ExpectedInclude: "sendgrid.net"},
		},
		{
			name:    "unknown provider",
			records: map[string][]string{"acme.com": {"v=spf1 mx -all"}},
			want:    SPFCheck{Record: "v=spf1 mx -all"},
		},
		{
			name:    "no record",
			records: map[string][]string{"acme.com": {"v=spf10 nope", "spf1"}},
			include: "sendgrid.net",
			want:    SPFCheck{ExpectedInclude: "sendgrid.net"},
		},
		{
			name:    "domain doesn't exist",
			records: map[string][]string{},
			include: "sendgrid.net",
			want:    SPFCheck{ExpectedInclude: "sendgrid.net"},
		},
		{
			name:    "two records",
			records: map[string][]string{"acme.com": {"v=spf1 include:sendgrid.net ~all", "V=SPF1 -all"}},
			include: "sendgrid.net",
			want:    SPFCheck{ExpectedInclude: "sendgrid.net"},
			wantErr: "acme.com has 2 SPF records",
		},
		{
			name: "include loop and macros",
			records: map[string][]string{
				"acme.com":      {"v=spf1 include:_spf.acme.com include:%{i}._spf.example.com -all"},
				"_spf.acme.com": {"v=spf1 include:acme.com -all"},
			},
			include: "sendgrid.net",
			want:    SPFCheck{Record: "v=spf1 include:_spf.acme.com include:%{i}._spf.example.com -all", ExpectedInclude: "sendgrid.net"},
		},
		{
			name: "include beyond the lookup limit",
			records: map[string][]string{
				"acme.com":    {"v=spf1 include:a1.acme.com"},
				"a1.acme.com": {"v=spf1 include:a2.acme.com"}, "a2.acme.com": {"v=spf1 include:a3.acme.com"},
				"a3.acme.com": {"v=spf1 include:a4.acme.com"}, "a4.acme.com": {"v=spf1 include:a5.acme.com"},
				"a5.acme.com": {"v=spf1 include:a6.acme.com"}, "a6.acme.com": {"v=spf1 include:a7.acme.com"},
				"a7.acme.com": {"v=spf1 include:a8.acme.com"}, "a8.acme.com": {"v=spf1 include:a9.acme.com"},
				"a9.acme.com": {"v=spf1 include:a10.acme.com"}, "a10.acme.com": {"v=spf1 include:sendgrid.net"},
			},
			include: "sendgrid.net",
			want:    SPFCheck{Record: "v=spf1 include:a1.acme.com", ExpectedInclude: "sendgrid.net"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckSPF(context.Background(), fakeLookupTXT(c.records), "acme.com", c.include)
			if c.wantErr != "" {
				require.ErrorContains(t, got.Err, c.wantErr)
				got.Err = nil
			}
			require.Equal(t, c.want, *got)
		})
	}

	t.Run("lookup error", func(t *testing.T) {
		lookup := func(ctx context.Context, domain string) ([]string, error) {
			return nil, &net.DNSError{Err: "i/o timeout", Name: domain, IsTimeout: true}
		}
		got := CheckSPF(context.Background(), lookup, "acme.com", "sendgrid.net")
		require.ErrorContains(t, got.Err, "failed to look up the TXT records of acme.com")
		require.Empty(t, got.Record)
	})
}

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
