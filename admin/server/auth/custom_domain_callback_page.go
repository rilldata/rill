package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
)

// customDomainCallbackScript reads the nonce token from the URL fragment, removes it from the address bar
// and history, and POSTs it to the current URL (which keeps the state query parameter).
const customDomainCallbackScript = `(function () {
  var token = new URLSearchParams(window.location.hash.slice(1)).get("nonce_token");
  window.history.replaceState(null, "", window.location.pathname + window.location.search);
  if (!token) {
    document.getElementById("msg").textContent = "Sign-in failed: the login link is incomplete. Please try again.";
    return;
  }
  var form = document.getElementById("f");
  form.elements["nonce_token"].value = token;
  form.submit();
})();`

// customDomainCallbackPage is served by the custom domain login callback. It is static: the token never passes
// through the server in a URL, and the state query parameter is carried by the form's empty action.
const customDomainCallbackPage = `<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>Signing in…</title></head>
<body>
<p id="msg">Signing in…</p>
<noscript><p>JavaScript is required to finish signing in.</p></noscript>
<form id="f" method="POST" action=""><input type="hidden" name="nonce_token"></form>
<script>` + customDomainCallbackScript + `</script>
</body>
</html>
`

// customDomainCallbackCSP only allows the page's own inline script. It has no form-action: browsers apply that to
// the redirect after the POST too, and the final redirect may go to the frontend on another origin.
var customDomainCallbackCSP = func() string {
	sum := sha256.Sum256([]byte(customDomainCallbackScript))
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'; base-uri 'none'; frame-ancestors 'none'"
}()

func serveCustomDomainCallbackPage(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", customDomainCallbackCSP)
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(customDomainCallbackPage))
}
