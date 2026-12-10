package rduckdb

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

// Postgres and MySQL databases are attached before DuckDB's access is restricted, since DuckDB refuses to attach them afterwards.
// Their client libraries (libpq and libmysqlclient) do their own file access, which DuckDB does not check:
// for example, libpq appends TLS secrets to the file named by sslkeylogfile, and reads passwords from passfile.
// So connection strings from a project must be checked before they are attached.
// The functions below accept connection options that only affect the network connection,
// and certificate files inside a given directory (where Rill writes a connector's certificates).

// libpqKeywords are the libpq connection options that NormalizePostgresConnectionString accepts, besides the certificate files in libpqFileKeywords.
// It leaves out options that read or write local files (passfile, service, sslcrl, sslcrldir, sslkeylogfile),
// that only apply to Unix sockets (requirepeer), that start other authentication flows (krbsrvname, gsslib, gssdelegation, oauth_*, scram_*),
// and replication.
var libpqKeywords = map[string]bool{
	"application_name":          true,
	"channel_binding":           true,
	"client_encoding":           true,
	"connect_timeout":           true,
	"dbname":                    true,
	"fallback_application_name": true,
	"gssencmode":                true,
	"host":                      true,
	"hostaddr":                  true,
	"keepalives":                true,
	"keepalives_count":          true,
	"keepalives_idle":           true,
	"keepalives_interval":       true,
	"load_balance_hosts":        true,
	"max_protocol_version":      true,
	"min_protocol_version":      true,
	"options":                   true,
	"password":                  true,
	"port":                      true,
	"require_auth":              true,
	"ssl_max_protocol_version":  true,
	"ssl_min_protocol_version":  true,
	"sslcertmode":               true,
	"sslcompression":            true,
	"sslmode":                   true,
	"sslnegotiation":            true,
	"sslpassword":               true,
	"sslsni":                    true,
	"target_session_attrs":      true,
	"tcp_user_timeout":          true,
	"user":                      true,
}

// noPassfile is the passfile that NormalizePostgresConnectionString sets, so that libpq does not read ~/.pgpass.
// It cannot exist, since /dev/null is not a directory, and libpq silently ignores a passfile it cannot stat.
const noPassfile = "/dev/null/pgpass" //nolint:gosec // A path, not a credential.

// libpqFileKeywords are the libpq options that name certificate files, which must be inside the certificate directory.
var libpqFileKeywords = map[string]bool{
	"sslcert":     true,
	"sslkey":      true,
	"sslrootcert": true,
}

// NormalizePostgresConnectionString checks a libpq connection string (in the keyword/value or URI form)
// and returns an equivalent keyword/value connection string to use instead, so that what runs is exactly what was checked.
// It accepts the options in libpqKeywords, certificate files inside certDir (or sslrootcert=system), and TCP hosts only.
// Unless the connection string configures a client certificate and its key, it sets sslcertmode=disable,
// and it always sets passfile to a path that cannot exist (see noPassfile).
func NormalizePostgresConnectionString(dsn, certDir string) (string, error) {
	var params []connParam
	var err error
	if hasPrefixFold(dsn, "postgresql://") || hasPrefixFold(dsn, "postgres://") {
		params, err = parseLibpqURI(dsn)
	} else {
		params, err = parseLibpqKeyValues(dsn)
	}
	if err != nil {
		return "", fmt.Errorf("invalid postgres connection string: %w", err)
	}

	var hosts, hostaddrs, sslcert, sslkey string
	var hasHost, hasHostaddr bool
	for _, p := range params {
		// libpq uses the last value of an option that appears more than once.
		switch p.key {
		case "sslcert":
			sslcert = p.value
		case "sslkey":
			sslkey = p.value
		}
		switch {
		case libpqFileKeywords[p.key]:
			if p.value == "" || p.key == "sslrootcert" && p.value == "system" {
				continue
			}
			if !insideDir(p.value, certDir) {
				return "", fmt.Errorf("invalid postgres connection string: %q must be a file in the connector's temporary directory", p.key)
			}
		case !libpqKeywords[p.key]:
			return "", fmt.Errorf("invalid postgres connection string: option %q is not allowed", p.key)
		case p.key == "dbname" && (strings.Contains(p.value, "=") || hasPrefixFold(p.value, "postgresql://") || hasPrefixFold(p.value, "postgres://")):
			// libpq can expand a dbname that is itself a connection string.
			return "", errors.New("invalid postgres connection string: dbname must be a database name")
		case p.key == "host":
			hosts, hasHost = p.value, true
		case p.key == "hostaddr":
			hostaddrs, hasHostaddr = p.value, true
		}
	}

	// Without a host, libpq connects to a Unix socket. Require a TCP host or address for every entry of the host list.
	if !hasHost && !hasHostaddr {
		return "", errors.New("invalid postgres connection string: a host is required")
	}
	hostList := strings.Split(hosts, ",")
	addrList := strings.Split(hostaddrs, ",")
	if hasHost && hasHostaddr && len(hostList) != len(addrList) {
		return "", errors.New("invalid postgres connection string: host and hostaddr must have the same number of entries")
	}
	for i := range max(len(hostList), len(addrList)) {
		var host, addr string
		if hasHost {
			host = strings.TrimSpace(hostList[i])
		}
		if hasHostaddr {
			addr = strings.TrimSpace(addrList[i])
		}
		if host == "" && addr == "" {
			return "", errors.New("invalid postgres connection string: hosts must not be empty")
		}
		if strings.HasPrefix(host, "/") || strings.HasPrefix(host, "@") || strings.HasPrefix(host, "\\") {
			return "", errors.New("invalid postgres connection string: Unix socket hosts are not allowed")
		}
	}

	// libpq reads the files it is not given from the runtime user's home directory: ~/.postgresql/postgresql.crt and postgresql.key, and ~/.pgpass.
	// Unless the connection string configures both a client certificate and its key, don't let libpq send a client certificate,
	// and point passfile at a path that cannot exist.
	if sslcert != "" && sslkey == "" {
		return "", errors.New("invalid postgres connection string: sslkey is required with sslcert")
	}
	if sslcert == "" {
		params = slices.DeleteFunc(params, func(p connParam) bool { return p.key == "sslcertmode" })
		params = append(params, connParam{key: "sslcertmode", value: "disable"})
	}
	params = append(params, connParam{key: "passfile", value: noPassfile})

	var b strings.Builder
	for i, p := range params {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(p.key)
		b.WriteByte('=')
		b.WriteString(libpqQuote(p.value))
	}
	return b.String(), nil
}

// mysqlKeywords are the options of DuckDB's mysql extension that CheckMySQLConnectionString accepts, besides the certificate files in mysqlFileKeywords.
// It leaves out socket.
var mysqlKeywords = map[string]bool{
	"compress":   true,
	"database":   true,
	"db":         true,
	"host":       true,
	"passwd":     true,
	"password":   true,
	"port":       true,
	"ssl_cipher": true,
	"ssl_mode":   true,
	"user":       true,
}

// mysqlFileKeywords are the options of DuckDB's mysql extension that name certificate files, which must be inside the certificate directory.
var mysqlFileKeywords = map[string]bool{
	"ssl_ca":      true,
	"ssl_capath":  true,
	"ssl_cert":    true,
	"ssl_crl":     true,
	"ssl_crlpath": true,
	"ssl_key":     true,
}

// CheckMySQLConnectionString checks a connection string for DuckDB's mysql extension, in the keyword=value or mysql:// URI form.
// It accepts the options in mysqlKeywords, certificate files inside certDir, and no Unix sockets.
// Since the extension's exact parsing rules are not documented, it rejects anything that could be split differently:
// quotes and backslashes, and semicolons or extra '=' signs in keyword=value values.
func CheckMySQLConnectionString(dsn, certDir string) error {
	if strings.ContainsAny(dsn, "'\"\\\x00") {
		return errors.New("invalid mysql connection string: quotes and backslashes are not allowed")
	}
	if hasPrefixFold(dsn, "mysql://") || hasPrefixFold(dsn, "mysqlx://") {
		return checkMySQLURI(dsn)
	}

	seen := make(map[string]bool)
	for _, token := range strings.Fields(dsn) {
		key, value, ok := strings.Cut(token, "=")
		if !ok || key == "" || strings.ContainsAny(value, "=;") {
			return fmt.Errorf("invalid mysql connection string: expected key=value pairs")
		}
		key = strings.ToLower(key)
		if seen[key] {
			return fmt.Errorf("invalid mysql connection string: duplicate option %q", key)
		}
		seen[key] = true
		switch {
		case mysqlFileKeywords[key]:
			if !insideDir(value, certDir) {
				return fmt.Errorf("invalid mysql connection string: %q must be a file in the connector's temporary directory", key)
			}
		case !mysqlKeywords[key]:
			return fmt.Errorf("invalid mysql connection string: option %q is not allowed", key)
		case key == "host" && strings.HasPrefix(value, "/"):
			return errors.New("invalid mysql connection string: Unix socket hosts are not allowed")
		}
	}
	return nil
}

// checkMySQLURI checks a mysql:// URI: mysql://[user[:password]@]host[:port][/database][?ssl-mode=...].
func checkMySQLURI(dsn string) error {
	if strings.ContainsAny(dsn, " \t\r\n") {
		return errors.New("invalid mysql connection string: whitespace is not allowed")
	}
	_, rest, _ := strings.Cut(dsn, "://")
	authority, query, _ := strings.Cut(rest, "?")
	authority, _, _ = strings.Cut(authority, "/")
	if i := strings.LastIndex(authority, "@"); i >= 0 {
		authority = authority[i+1:]
	}
	host, err := url.PathUnescape(authority)
	if err != nil {
		return errors.New("invalid mysql connection string: invalid host")
	}
	if strings.HasPrefix(host, "/") {
		return errors.New("invalid mysql connection string: Unix socket hosts are not allowed")
	}
	if query == "" {
		return nil
	}
	for _, kv := range strings.Split(query, "&") {
		key, _, _ := strings.Cut(kv, "=")
		key, err := url.QueryUnescape(key)
		if err != nil {
			return errors.New("invalid mysql connection string: invalid query parameter")
		}
		if key != "ssl-mode" && key != "ssl_mode" {
			return fmt.Errorf("invalid mysql connection string: option %q is not allowed", key)
		}
	}
	return nil
}

type connParam struct {
	key   string
	value string
}

// parseLibpqKeyValues parses a libpq connection string in the keyword/value form, following libpq's conninfo_parse.
func parseLibpqKeyValues(s string) ([]connParam, error) {
	var params []connParam
	i := 0
	for {
		for i < len(s) && isLibpqSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return params, nil
		}

		// Keyword, up to '=' or whitespace.
		start := i
		for i < len(s) && s[i] != '=' && !isLibpqSpace(s[i]) {
			i++
		}
		key := s[start:i]
		for i < len(s) && isLibpqSpace(s[i]) {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			return nil, fmt.Errorf("missing \"=\" after %q", key)
		}
		i++
		for i < len(s) && isLibpqSpace(s[i]) {
			i++
		}

		// Value, either quoted or up to whitespace; a backslash escapes the next character in both.
		var value strings.Builder
		if i < len(s) && s[i] == '\'' {
			i++
			for {
				if i >= len(s) {
					return nil, errors.New("unterminated quoted string")
				}
				if s[i] == '\\' {
					i++
					if i < len(s) {
						value.WriteByte(s[i])
						i++
					}
					continue
				}
				if s[i] == '\'' {
					i++
					break
				}
				value.WriteByte(s[i])
				i++
			}
		} else {
			for i < len(s) && !isLibpqSpace(s[i]) {
				if s[i] == '\\' {
					i++
					if i < len(s) {
						value.WriteByte(s[i])
						i++
					}
					continue
				}
				value.WriteByte(s[i])
				i++
			}
		}
		if strings.ContainsRune(value.String(), 0) {
			return nil, errors.New("invalid character in value")
		}
		params = append(params, connParam{key: key, value: value.String()})
	}
}

// parseLibpqURI parses a postgres:// or postgresql:// URI, following libpq's conninfo_uri_parse_options:
// postgresql://[user[:password]@][host][:port][,...][/dbname][?param1=value1&...]
func parseLibpqURI(s string) ([]connParam, error) {
	_, rest, _ := strings.Cut(s, "://")
	var params []connParam

	// libpq looks for user credentials up to the first '@' before any '/'.
	if i := strings.IndexAny(rest, "@/"); i >= 0 && rest[i] == '@' {
		user, password, hasPassword := strings.Cut(rest[:i], ":")
		user, err := uriDecode(user)
		if err != nil {
			return nil, err
		}
		if user != "" {
			params = append(params, connParam{key: "user", value: user})
		}
		if hasPassword {
			password, err := uriDecode(password)
			if err != nil {
				return nil, err
			}
			params = append(params, connParam{key: "password", value: password})
		}
		rest = rest[i+1:]
	}

	// Hosts and ports, separated by commas, up to '/' or '?'.
	var hosts, ports []string
	for {
		var host string
		if strings.HasPrefix(rest, "[") {
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, errors.New("missing \"]\" in IPv6 host address")
			}
			host = rest[1:end]
			if host == "" {
				return nil, errors.New("empty IPv6 host address")
			}
			rest = rest[end+1:]
			if rest != "" && !strings.ContainsRune(":/?,", rune(rest[0])) {
				return nil, errors.New("unexpected character after IPv6 host address")
			}
		} else {
			end := strings.IndexAny(rest, ":/?,")
			if end < 0 {
				end = len(rest)
			}
			host, rest = rest[:end], rest[end:]
		}
		var port string
		if strings.HasPrefix(rest, ":") {
			end := strings.IndexAny(rest[1:], "/?,")
			if end < 0 {
				end = len(rest) - 1
			}
			port, rest = rest[1:end+1], rest[end+1:]
		}
		host, err := uriDecode(host)
		if err != nil {
			return nil, err
		}
		port, err = uriDecode(port)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, host)
		ports = append(ports, port)
		if strings.HasPrefix(rest, ",") {
			rest = rest[1:]
			continue
		}
		break
	}
	if strings.Join(hosts, "") != "" || len(hosts) > 1 {
		params = append(params, connParam{key: "host", value: strings.Join(hosts, ",")})
	}
	if strings.Join(ports, "") != "" {
		params = append(params, connParam{key: "port", value: strings.Join(ports, ",")})
	}

	if strings.HasPrefix(rest, "/") {
		end := strings.IndexByte(rest, '?')
		if end < 0 {
			end = len(rest)
		}
		dbname, err := uriDecode(rest[1:end])
		if err != nil {
			return nil, err
		}
		if dbname != "" {
			params = append(params, connParam{key: "dbname", value: dbname})
		}
		rest = rest[end:]
	}

	if strings.HasPrefix(rest, "?") {
		for _, kv := range strings.Split(rest[1:], "&") {
			key, value, ok := strings.Cut(kv, "=")
			if !ok {
				return nil, fmt.Errorf("missing key/value separator \"=\" in URI query parameter %q", kv)
			}
			key, err := uriDecode(key)
			if err != nil {
				return nil, err
			}
			value, err = uriDecode(value)
			if err != nil {
				return nil, err
			}
			// Like libpq, accept the JDBC-style ssl=true.
			if key == "ssl" && value == "true" {
				key, value = "sslmode", "require"
			}
			params = append(params, connParam{key: key, value: value})
		}
		rest = ""
	}
	if rest != "" {
		return nil, fmt.Errorf("unexpected input %q in URI", rest)
	}
	return params, nil
}

// uriDecode decodes percent-encoded characters like libpq's conninfo_uri_decode, which rejects %00.
func uriDecode(s string) (string, error) {
	res, err := url.PathUnescape(s)
	if err != nil {
		return "", fmt.Errorf("invalid percent-encoded token %q", s)
	}
	if strings.ContainsRune(res, 0) {
		return "", errors.New("forbidden value %00 in percent-encoded value")
	}
	return res, nil
}

// libpqQuote quotes a value for a keyword/value connection string, if needed.
func libpqQuote(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\n\r\f\v'\\") {
		return v
	}
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `'`, `\'`)
	return "'" + v + "'"
}

func isLibpqSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

// insideDir reports whether path is an absolute path strictly inside dir, after cleaning.
// It is false if dir is empty.
func insideDir(path, dir string) bool {
	if dir == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(dir, filepath.Clean(path))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}
