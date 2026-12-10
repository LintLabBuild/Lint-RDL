// Package brand holds the company logo as icon PNGs (made by
// tools/brand/gen.py from assets/brand/logo.png).
package brand

import "embed"

//go:embed icon-*.png
var files embed.FS

// PNG returns the logo icon at n×n pixels. n must be 16, 32, 48 or 128.
func PNG(n int) []byte {
	b, err := files.ReadFile("icon-" + itoa(n) + ".png")
	if err != nil {
		return nil
	}
	return b
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}
