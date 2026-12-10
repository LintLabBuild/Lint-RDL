package brand

import (
	"bytes"
	"image/png"
	"testing"
)

func TestIcons(t *testing.T) {
	for _, n := range []int{16, 32, 48, 128} {
		img, err := png.Decode(bytes.NewReader(PNG(n)))
		if err != nil || img.Bounds().Dx() != n || img.Bounds().Dy() != n {
			t.Errorf("icon %d: %v", n, err)
		}
	}
}
