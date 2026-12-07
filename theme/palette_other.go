//go:build !unix

package theme

import "github.com/lucasb-eyer/go-colorful"

func queryPalette() map[int]colorful.Color { return nil }
