// Where is the Go backend?
//
// Leave this empty when the Go server also serves these pages (local testing,
// or hosting everything behind one Cloudflare Tunnel).
//
// When the pages are hosted somewhere else (e.g. Cloudflare Pages), set this to
// the backend's public URL, e.g. "https://gamenight-api.example.com", and start
// the backend with ALLOWED_ORIGINS set to the pages' URL.
window.GAMENIGHT_API = "";
