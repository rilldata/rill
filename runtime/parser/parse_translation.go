package parser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
)

// Translations are JSON files at `locales/<locale>.json` that map message keys to translated strings for a locale.
// For example, `locales/es.json` may contain `{"adtech_avg_bid_floor": "Precio mínimo medio"}`.
// The resource name is the locale, which is derived from the file name.

// translationLocaleRegexp validates locales loosely following BCP 47 language tags,
// such as "es", "pt-BR" and "zh-Hant-TW".
var translationLocaleRegexp = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)

// parseTranslation parses a translation JSON file and adds the resulting resource to p.Resources.
func (p *Parser) parseTranslation(ctx context.Context, path string) error {
	locale, ok := translationLocaleForPath(path)
	if !ok {
		panic(fmt.Errorf("parseTranslation called with invalid translation path %q", path))
	}

	data, err := p.Repo.Get(ctx, path)
	if err != nil {
		if os.IsNotExist(err) {
			// This is a dirty parse where a file disappeared during parsing.
			// Due to the clear-and-rebuild behavior, we can safely continue parsing.
			return nil
		}
		return err
	}
	if len(data) > maxFileSize {
		return fmt.Errorf("size %d bytes exceeds max size of %d bytes", len(data), maxFileSize)
	}

	if !translationLocaleRegexp.MatchString(locale) {
		return fmt.Errorf("invalid locale %q: the file name must be a language tag such as \"es\" or \"pt-BR\"", locale)
	}

	// Decode into map[string]any first, so a non-string value is reported with its key instead of as a generic type error.
	// Nested objects are not supported; keys should be flat, such as "adtech_avg_bid_floor".
	var raw map[string]any
	err = json.Unmarshal([]byte(data), &raw)
	if err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if raw == nil {
		return errors.New("translation files must contain a JSON object of message keys to translated strings")
	}
	messages := make(map[string]string, len(raw))
	for k, v := range raw {
		if strings.TrimSpace(k) == "" {
			return errors.New("message keys must not be empty")
		}
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf("invalid value for message %q: expected a string", k)
		}
		messages[k] = s
	}

	r, err := p.insertResource(ResourceKindTranslation, locale, []string{path}, nil, nil)
	if err != nil {
		return err
	}
	// NOTE: After calling insertResource, we can't return an error. Must call p.addParseError instead.

	r.TranslationSpec = &runtimev1.TranslationSpec{
		Messages: messages,
	}

	return nil
}

// pathIsTranslation returns true if the path declares a translation.
func pathIsTranslation(path string) bool {
	_, ok := translationLocaleForPath(path)
	return ok
}

// translationLocaleForPath returns the locale for a path, or false if the path does not declare a translation.
// Translations are declared by JSON files directly inside the `locales` directory, i.e. `/locales/<locale>.json`.
func translationLocaleForPath(path string) (string, bool) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 2 || parts[0] != "locales" {
		return "", false
	}
	locale, ok := strings.CutSuffix(parts[1], ".json")
	if !ok || locale == "" {
		return "", false
	}
	return locale, true
}
