package daw

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseHexColor converts a #RRGGBB (or RRGGBB) hex color string into FL
// Studio's 0x00BBGGRR integer color representation.
func ParseHexColor(raw string) (int, error) {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(trimmed) != 6 {
		return 0, fmt.Errorf("%w: color must be #RRGGBB", ErrValueOutOfRange)
	}
	rgb, err := strconv.ParseUint(trimmed, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid hex color %q", ErrValueOutOfRange, raw)
	}
	r := int((rgb >> 16) & 0xFF)
	g := int((rgb >> 8) & 0xFF)
	b := int(rgb & 0xFF)
	return (b << 16) | (g << 8) | r, nil
}

// FormatHexColor converts FL Studio's 0x--BBGGRR integer color into a #RRGGBB
// hex string.
func FormatHexColor(bgr int) string {
	masked := bgr & 0xFFFFFF
	r := masked & 0xFF
	g := (masked >> 8) & 0xFF
	b := (masked >> 16) & 0xFF
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}
