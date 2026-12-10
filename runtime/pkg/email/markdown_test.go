package email

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderMarkdown(t *testing.T) {
	const p = `<p style="margin:0 0 16px 0;">`
	const a = `" style="color:#0f766e;text-decoration:underline;">`
	cases := []struct {
		name     string
		src      string
		wantHTML string
		wantText string
	}{
		{
			name:     "empty",
			src:      "  \n ",
			wantHTML: "",
			wantText: "",
		},
		{
			name:     "bold and italics",
			src:      "Your **weekly** report is _ready_ and *fresh*.",
			wantHTML: p + "Your <strong>weekly</strong> report is <em>ready</em> and <em>fresh</em>.</p>",
			wantText: "Your weekly report is ready and fresh.",
		},
		{
			name:     "nested and unmatched",
			src:      "**bold _and italic_** and a lone ** and * star",
			wantHTML: p + "<strong>bold <em>and italic</em></strong> and a lone ** and * star</p>",
			wantText: "bold and italic and a lone ** and * star",
		},
		{
			name:     "underscores inside words",
			src:      "snake_case_name and _italic_",
			wantHTML: p + "snake_case_name and <em>italic</em></p>",
			wantText: "snake_case_name and italic",
		},
		{
			name:     "links",
			src:      "[Privacy](https://acme.com/privacy) · [Support](mailto:support@acme.com) · [https://acme.com](https://acme.com)",
			wantHTML: p + `<a href="https://acme.com/privacy` + a + `Privacy</a> · <a href="mailto:support@acme.com` + a + `Support</a> · <a href="https://acme.com` + a + `https://acme.com</a></p>`,
			wantText: "Privacy (https://acme.com/privacy) · Support (support@acme.com) · https://acme.com",
		},
		{
			name:     "unsafe links are text",
			src:      "[click](javascript:alert(1)) [x](ftp://acme.com) [y](/relative)",
			wantHTML: p + "[click](javascript:alert(1)) [x](ftp://acme.com) [y](/relative)</p>",
			wantText: "[click](javascript:alert(1)) [x](ftp://acme.com) [y](/relative)",
		},
		{
			name:     "html is text",
			src:      `<b>hi</b> <img src="x" onerror="alert(1)"> & "quotes"`,
			wantHTML: p + `&lt;b&gt;hi&lt;/b&gt; &lt;img src=&#34;x&#34; onerror=&#34;alert(1)&#34;&gt; &amp; &#34;quotes&#34;</p>`,
			wantText: `<b>hi</b> <img src="x" onerror="alert(1)"> & "quotes"`,
		},
		{
			name:     "escapes",
			src:      `Spend \*weekly\* \[x\](https://evil.com) \- \\ \_`,
			wantHTML: p + `Spend *weekly* [x](https://evil.com) - \ _</p>`,
			wantText: `Spend *weekly* [x](https://evil.com) - \ _`,
		},
		{
			name:     "paragraphs, line breaks and lists",
			src:      "Hi team,\nhere is this week's spend.\n\n- Pacing is **on track**\n- Holiday campaigns\n  start Monday\n* Last item\nAfter the list\n\n# Heading",
			wantHTML: p + "Hi team,<br />here is this week&#39;s spend.</p>" + `<ul style="margin:0 0 16px 0;padding:0 0 0 24px;">` + `<li style="margin:0 0 4px 0;">Pacing is <strong>on track</strong></li><li style="margin:0 0 4px 0;">Holiday campaigns start Monday</li><li style="margin:0 0 4px 0;">Last item After the list</li></ul>` + p + "# Heading</p>",
			wantText: "Hi team,\nhere is this week's spend.\n\n- Pacing is on track\n- Holiday campaigns start Monday\n- Last item After the list\n\n# Heading",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotHTML, gotText := RenderMarkdown(tc.src, "#0f766e")
			require.Equal(t, tc.wantHTML, string(gotHTML))
			require.Equal(t, tc.wantText, gotText)
		})
	}
}
