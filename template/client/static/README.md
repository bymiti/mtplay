`npm run build` writes the browser client to `static/dist/`, which the Go
server embeds. This file keeps the folder in git so the Go code compiles
before the client is built.
