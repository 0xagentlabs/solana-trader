//go:build release

package webui

import _ "embed"

//go:embed dist.zip
var bundle []byte
