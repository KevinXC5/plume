//go:build !darwin

package ui

import _ "embed"

//go:embed assets/icon-light.png
var embeddedIconLight []byte

//go:embed assets/icon-dark.png
var embeddedIconDark []byte

func applyPlatformAppIcon(_ bool) {}
