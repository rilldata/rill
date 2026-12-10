package email

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Default colors of branded notification emails, for the colors a template doesn't set.
const (
	DefaultPrimaryColor    = "#1d4ed8"
	DefaultHeaderColor     = "#ffffff"
	DefaultBackgroundColor = "#ffffff"
	DefaultTextColor       = "#111827"
)

// MinContrastRatio is the lowest contrast between text and its background that brand colors should have (WCAG AA for normal text).
const MinContrastRatio = 4.5

// hexColorRegexp matches the hex colors accepted in notification templates.
var hexColorRegexp = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// NormalizeHexColor validates a hex color such as "#0F766E" or "#FFF" and returns it in the six-digit lowercase form.
func NormalizeHexColor(c string) (string, error) {
	c = strings.TrimSpace(c)
	if !hexColorRegexp.MatchString(c) {
		return "", fmt.Errorf("invalid color %q: must be a hex color such as \"#0F766E\"", c)
	}
	c = strings.ToLower(c)
	if len(c) == 4 {
		c = "#" + strings.Repeat(c[1:2], 2) + strings.Repeat(c[2:3], 2) + strings.Repeat(c[3:4], 2)
	}
	return c, nil
}

// ContrastRatio returns the WCAG contrast ratio between two hex colors, from 1 to 21.
func ContrastRatio(a, b string) (float64, error) {
	la, err := relativeLuminance(a)
	if err != nil {
		return 0, err
	}
	lb, err := relativeLuminance(b)
	if err != nil {
		return 0, err
	}
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05), nil
}

// relativeLuminance returns the WCAG relative luminance of a hex color.
func relativeLuminance(c string) (float64, error) {
	c, err := NormalizeHexColor(c)
	if err != nil {
		return 0, err
	}
	var channels [3]float64
	for i := range channels {
		v, err := strconv.ParseUint(c[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return 0, err
		}
		s := float64(v) / 255
		if s <= 0.03928 {
			channels[i] = s / 12.92
		} else {
			channels[i] = math.Pow((s+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*channels[0] + 0.7152*channels[1] + 0.0722*channels[2], nil
}

// ButtonTextColor returns the text color for buttons with the given background: white, or black if white has too little contrast.
func ButtonTextColor(background string) string {
	white, err := ContrastRatio(background, "#ffffff")
	if err != nil {
		return "#ffffff"
	}
	black, err := ContrastRatio(background, "#000000")
	if err != nil || white >= MinContrastRatio || white >= black {
		return "#ffffff"
	}
	return "#000000"
}
