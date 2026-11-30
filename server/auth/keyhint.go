package auth

// KeyHint is the short form of a client key that the panel shows: its first and last four
// characters. It is computed when the key is set and stored with the domain, so the panel never
// needs the whole key back. A key too short to show is hidden entirely.
func KeyHint(key string) string {
	if key == "" {
		return ""
	}
	if len(key) < 12 {
		return "…"
	}
	return key[:4] + "…" + key[len(key)-4:]
}
