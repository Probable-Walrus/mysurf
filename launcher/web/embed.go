package web

import "embed"

//go:embed index.html app.css icon.svg *.js pictures
var Page embed.FS
