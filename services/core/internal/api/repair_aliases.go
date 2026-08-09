package api

import (
	_ "embed"
	"fmt"
)

//go:embed assets/webclip_icon.png
var webclipIconPNGBytes []byte

// webClipIconPNG returns the embedded Vidi Web Clip square PNG (180x180)
// derived from the product launcher artwork.
func webClipIconPNG() ([]byte, error) {
	if len(webclipIconPNGBytes) == 0 {
		return nil, fmt.Errorf("embedded web clip icon missing")
	}
	return webclipIconPNGBytes, nil
}
