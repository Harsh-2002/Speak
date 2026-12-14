package frontend

import "embed"

// Assets contains the browser UI files served by the backend.
//
//go:embed *.html *.css *.js *.svg *.woff2 *.txt *.png
var Assets embed.FS
